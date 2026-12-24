// Publishing, unpublishing and deletion. All of them end in announce. A change
// that the website can see also goes to the webhooks.

package content

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"uuid"

	"connectrpc.com/connect/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/dusansimic/cmsy/server/internal/db"
	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/gen/tenantdb"
	"github.com/dusansimic/cmsy/server/internal/rpcerr"
	"github.com/dusansimic/cmsy/server/internal/schema"
	"github.com/dusansimic/cmsy/server/internal/webhooks/outbox"
)

// The changes that the website or other systems can see.
const (
	eventPublished   = outbox.EntryPublished
	eventUnpublished = outbox.EntryUnpublished
	eventDeleted     = outbox.EntryDeleted
)

// announce records a change in the transaction that makes it. It has no values.
func (w *work) announce(
	ctx context.Context, event string, t schema.ContentType, id uuid.UUID, locales []string,
) error {
	if err := w.audit(ctx, event, t, id, locales); err != nil {
		return err
	}
	// remove tells the webhooks itself, and only about a published entry.
	if event == eventDeleted {
		return nil
	}
	return w.notify(ctx, event, t, id, locales)
}

func (w *work) audit(
	ctx context.Context, event string, t schema.ContentType, id uuid.UUID, locales []string,
) error {
	details := map[string]string{"type": t.Name, "entry": id.String()}
	if len(locales) > 0 {
		details["languages"] = strings.Join(slices.Sorted(slices.Values(locales)), ", ")
	}
	return db.AddAuditEvent(ctx, w.tx, &w.tenant.ID, event, details)
}

// notify adds the event for the webhooks. locales are the changed languages.
func (w *work) notify(
	ctx context.Context, event string, t schema.ContentType, id uuid.UUID, locales []string,
) error {
	// The website does not know hidden languages, and a type without languages
	// has an empty list.
	shown := []string{}
	if hasLanguages(t) {
		shown = append(shown, w.sorted(locales)...)
	}
	tenant := outbox.Tenant{ID: w.tenant.ID, Slug: w.tenant.Slug}
	return outbox.Emit(ctx, w.tx, w.db, tenant, outbox.Event{
		Type: event, Entry: &outbox.Entry{ID: id, Type: t.Name}, Locales: shown,
	})
}

// copyRows copies the columns of the fields from the draft rows of a table to
// the published rows. A blocks field gets the value of row in place of the
// value of the draft. It never deletes a row, so the values of hidden fields
// stay.
func copyRows(
	ctx context.Context, tx pgx.Tx, table string, fields []schema.Field, translated bool, args pgx.NamedArgs,
	row values,
) error {
	keys := []string{"doc_id", "state"}
	where := " WHERE doc_id = @doc AND state = 'draft'"
	if translated {
		keys = append(keys, "locale")
		where += " AND locale = ANY(@locales)"
	}
	var columns, from []string
	for _, f := range fields {
		if f.Linked() {
			continue
		}
		columns = append(columns, quote(f.Name))
		if f.Kind != schema.Blocks {
			from = append(from, quote(f.Name))
			continue
		}
		var body []byte
		if value, ok := row[f.ID]; ok {
			var err error
			if body, err = encodeJSON(value); err != nil {
				return err
			}
		}
		param := "b" + strconv.Itoa(len(from))
		args[param] = body
		from = append(from, "@"+param+"::jsonb")
	}
	selected := append([]string{"doc_id", "'published'"}, append(slices.Clone(keys[2:]), from...)...)
	sql := "INSERT INTO " + quote(table) + " (" + strings.Join(append(slices.Clone(keys), columns...), ", ") +
		") SELECT " + strings.Join(selected, ", ") + " FROM " + quote(table) + where +
		" ON CONFLICT (" + strings.Join(keys, ", ") + ") " + update(columns)
	_, err := execute(ctx, tx, sql, args)
	return err
}

// publishRows makes the draft of the visible fields the published version, in
// the shared fields and in the locales. v is the draft as it goes to the
// website.
func (c *catalog) publishRows(
	ctx context.Context, tx pgx.Tx, t schema.ContentType, id uuid.UUID, locales []string, v *version,
) error {
	args := pgx.NamedArgs{"doc": id, "locales": locales}
	shared, translated := visibleFields(t, false), visibleFields(t, true)
	if err := copyRows(ctx, tx, t.Table(), shared, false, args, v.shared); err != nil {
		return fmt.Errorf("publish the entry: %w", err)
	}
	if t.Translated() {
		// The blocks are different in each language, so each one has its own
		// statement.
		groups := [][]string{locales}
		if slices.ContainsFunc(translated, func(f schema.Field) bool { return f.Kind == schema.Blocks }) {
			groups = nil
			for _, code := range locales {
				groups = append(groups, []string{code})
			}
		}
		for _, group := range groups {
			args := pgx.NamedArgs{"doc": id, "locales": group}
			var row values
			if len(group) == 1 {
				row = v.locales[group[0]]
			}
			if err := copyRows(ctx, tx, t.LanguageTable(), translated, true, args, row); err != nil {
				return fmt.Errorf("publish the languages: %w", err)
			}
		}
	}

	// The links of the blocks come from the value that goes to the website.
	for _, f := range t.Fields {
		if f.Kind != schema.Blocks || f.Hidden {
			continue
		}
		rows := map[string]values{"": v.shared}
		if f.Translated {
			rows = map[string]values{}
			for _, code := range locales {
				rows[code] = v.locales[code]
			}
		}
		for _, locale := range slices.Sorted(maps.Keys(rows)) {
			refs := c.references(f, rows[locale][f.ID])
			if _, err := syncLinks(ctx, tx, id, published, locale, f.ID, refs); err != nil {
				return fmt.Errorf("publish the links of the blocks: %w", err)
			}
		}
	}

	// The other links are the same as in the draft.
	var fields []uuid.UUID
	for _, f := range t.Fields {
		if (f.Linked() || f.Kind == schema.RichText) && !f.Hidden {
			fields = append(fields, f.ID)
		}
	}
	if len(fields) == 0 {
		return nil
	}
	args["fields"] = fields
	const which = ` AND field_id = ANY(@fields) AND (locale IS NULL OR locale = ANY(@locales))`
	for _, sql := range []string{
		"DELETE FROM links WHERE source_id = @doc AND state = 'published'" + which,
		`INSERT INTO links (source_id, state, field_id, locale, position, target_id, target_asset)
	SELECT source_id, 'published', field_id, locale, position, target_id, target_asset
	FROM links WHERE source_id = @doc AND state = 'draft'` + which,
	} {
		if _, err := execute(ctx, tx, sql, args); err != nil {
			return fmt.Errorf("publish the links: %w", err)
		}
	}
	return nil
}

// publish publishes the draft: the shared fields and the locales.
func (w *work) publish(ctx context.Context, id uuid.UUID, revision int64, locales []string) error {
	doc, t, err := w.changedEntry(ctx, id, revision)
	if err != nil {
		return err
	}
	switch {
	case hasLanguages(t):
		if len(locales) == 0 {
			return rpcerr.Invalid("select the languages to publish")
		}
		for _, code := range locales {
			if err := w.checkLanguage(code); err != nil {
				return err
			}
		}
	case len(locales) > 0:
		return schemaChanged(t.Name)
	default:
		// Nobody can select them, so all languages of the draft are published.
		if locales, err = w.languagesOf(ctx, t, id, draft); err != nil {
			return fmt.Errorf("find the languages: %w", err)
		}
	}
	versions, err := w.load(ctx, t, id, draft)
	if err != nil {
		return err
	}
	if versions[draft] == nil {
		return errors.New("the entry has no draft")
	}
	// The website gets no hidden parts of blocks, so they are not checked.
	v := w.pruneVersion(t, versions[draft], live)
	for _, code := range locales {
		if hasLanguages(t) && v.locales[code] == nil {
			return rpcerr.Invalid("the draft does not have one of the languages")
		}
	}
	// The errors of all fields and languages, not only the first.
	locales = w.sorted(locales)
	problems := w.validate(t, v, locales)
	wrong, err := w.wrongAssets(ctx, t, v, locales)
	if err != nil {
		return err
	}
	problems = append(problems, wrong...)
	taken, err := w.duplicates(ctx, t, id, locales)
	if err != nil {
		return err
	}
	if problems = append(problems, taken...); len(problems) > 0 {
		return invalidEntry(connect.CodeFailedPrecondition, problems)
	}

	// An entry that gets a new language can become visible through a relation.
	moved := doc.Status == statusDraft
	if !moved && hasLanguages(t) {
		before, err := w.languagesOf(ctx, t, id, published)
		if err != nil {
			return fmt.Errorf("find the published languages: %w", err)
		}
		moved = slices.ContainsFunc(locales, func(code string) bool { return !slices.Contains(before, code) })
	}

	err = w.savepoint(ctx, func(tx pgx.Tx) error { return w.publishRows(ctx, tx, t, id, locales, v) })
	if f, duplicate := duplicateField(t, err); duplicate {
		// Another entry was published with the same value just now.
		taken, err := w.duplicates(ctx, t, id, locales)
		if err != nil {
			return err
		}
		if len(taken) == 0 {
			taken = append(taken, fieldError(f, "", cmsyv1.FieldErrorKind_FIELD_ERROR_KIND_NOT_UNIQUE, ""))
		}
		return invalidEntry(connect.CodeFailedPrecondition, taken)
	}
	if err != nil {
		return err
	}
	status, err := w.status(ctx, t, id)
	if err != nil {
		return err
	}
	if err := w.q.MarkPublished(ctx, tenantdb.MarkPublishedParams{ID: id, Status: status}); err != nil {
		return fmt.Errorf("save the entry: %w", err)
	}
	w.feed.add(t, id, moved)
	if err := w.audit(ctx, eventPublished, t, id, locales); err != nil {
		return err
	}
	// A shared field shows in each published language, and this publishing can
	// change it. So the event then names all of them.
	changed := locales
	if hasLanguages(t) && len(visibleFields(t, false)) > 0 {
		if changed, err = w.languagesOf(ctx, t, id, published); err != nil {
			return fmt.Errorf("find the published languages: %w", err)
		}
	}
	return w.notify(ctx, eventPublished, t, id, changed)
}

// languagesOf gives all languages of one version, also hidden ones.
func (w *work) languagesOf(
	ctx context.Context, t schema.ContentType, id uuid.UUID, s state,
) ([]string, error) {
	if !t.Translated() {
		return nil, nil
	}
	rows, err := w.tx.Query(ctx, "SELECT locale FROM "+quote(t.LanguageTable())+
		" WHERE doc_id = @doc AND state = @state", noCache, pgx.NamedArgs{"doc": id, "state": string(s)})
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// deletePublished removes the full published version. It tells if there was one.
func (w *work) deletePublished(ctx context.Context, t schema.ContentType, id uuid.UUID) (bool, error) {
	args := pgx.NamedArgs{"doc": id}
	// The rows of the languages go with the row.
	tag, err := execute(ctx, w.tx, "DELETE FROM "+quote(t.Table())+" WHERE doc_id = @doc AND state = 'published'", args)
	if err != nil {
		return false, err
	}
	_, err = execute(ctx, w.tx, "DELETE FROM links WHERE source_id = @doc AND state = 'published'", args)
	return tag.RowsAffected() > 0, err
}

// removeLanguages removes languages from the published version, and the full
// version if no language stays. It returns the removed languages.
func (w *work) removeLanguages(
	ctx context.Context, t schema.ContentType, id uuid.UUID, locales []string,
) ([]string, error) {
	args := pgx.NamedArgs{"doc": id, "locales": locales}
	rows, err := w.tx.Query(ctx, "DELETE FROM "+quote(t.LanguageTable())+
		" WHERE doc_id = @doc AND state = 'published' AND locale = ANY(@locales) RETURNING locale", noCache, args)
	if err != nil {
		return nil, err
	}
	removed, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(removed) == 0 {
		return nil, err
	}
	_, err = execute(ctx, w.tx,
		"DELETE FROM links WHERE source_id = @doc AND state = 'published' AND locale = ANY(@locales)", args)
	if err != nil {
		return nil, err
	}
	left, err := w.languagesOf(ctx, t, id, published)
	if err != nil || len(left) > 0 {
		return removed, err
	}
	_, err = w.deletePublished(ctx, t, id)
	return removed, err
}

// unpublish takes the locales from the website. No locales means the full
// entry, for a type without languages. An entry that is not published does not
// change.
func (w *work) unpublish(ctx context.Context, id uuid.UUID, revision int64, locales []string) error {
	_, t, err := w.changedEntry(ctx, id, revision)
	if err != nil {
		return err
	}
	switch {
	case !hasLanguages(t) && len(locales) > 0:
		return schemaChanged(t.Name)
	case hasLanguages(t) && len(locales) == 0:
		// Publishing does not change the revision, so the caller can have an old
		// view. It must not take languages that the caller did not see.
		shown, err := w.hasRow(ctx, t, id, published, w.languages)
		if err != nil {
			return fmt.Errorf("find the published languages: %w", err)
		}
		if shown != "" {
			return entryChanged()
		}
	}
	for _, code := range locales {
		if err := w.checkLanguage(code); err != nil {
			return err
		}
	}
	var (
		removed []string
		changed bool
	)
	if len(locales) == 0 {
		if removed, err = w.languagesOf(ctx, t, id, published); err == nil {
			changed, err = w.deletePublished(ctx, t, id)
		}
	} else {
		removed, err = w.removeLanguages(ctx, t, id, locales)
		changed = len(removed) > 0
	}
	if err != nil {
		return fmt.Errorf("unpublish the entry: %w", err)
	}
	if !changed {
		return nil
	}
	status, err := w.status(ctx, t, id)
	if err != nil {
		return err
	}
	if err := w.q.MarkUnpublished(ctx, tenantdb.MarkUnpublishedParams{ID: id, Status: status}); err != nil {
		return fmt.Errorf("save the entry: %w", err)
	}
	w.feed.add(t, id, true)
	return w.announce(ctx, eventUnpublished, t, id, removed)
}

func inUse() error {
	return rpcerr.New(connect.CodeFailedPrecondition, cmsyv1.ErrorReason_ERROR_REASON_ENTRY_IN_USE,
		"other entries link to this entry")
}

// remove deletes an entry with both versions. knownPublished tells that the
// caller saw a published entry.
func (w *work) remove(ctx context.Context, editor bool, id uuid.UUID, revision int64, knownPublished bool) error {
	// The lock stops new links, so the check below stays true.
	doc, t, err := w.entry(ctx, id, forDeletion)
	if err != nil {
		return err
	}
	if !editor && doc.FirstPublishedAt != nil {
		return rpcerr.New(connect.CodePermissionDenied, cmsyv1.ErrorReason_ERROR_REASON_ENTRY_WAS_PUBLISHED,
			"only an editor can delete an entry that was published")
	}
	// Publishing does not change the revision. The caller must know that the
	// website shows the entry.
	if doc.Revision != revision || doc.Status != statusDraft && !knownPublished {
		return entryChanged()
	}
	_, total, err := w.uses(ctx, t, id, 1)
	if err != nil {
		return err
	}
	if total > 0 {
		return inUse()
	}
	locales, err := w.languagesOf(ctx, t, id, draft)
	if err != nil {
		return fmt.Errorf("find the languages: %w", err)
	}
	// The webhooks and the change feed get it only if the website showed the
	// entry.
	wasPublished := doc.Status != statusDraft
	var shown []string
	if wasPublished {
		if shown, err = w.languagesOf(ctx, t, id, published); err != nil {
			return fmt.Errorf("find the published languages: %w", err)
		}
	}
	// Links of the entry to itself go first. Postgres checks them before it
	// deletes the rows that go with the document.
	if err := w.q.DeleteEntryLinks(ctx, id); err != nil {
		return fmt.Errorf("delete the links: %w", err)
	}
	_, err = execute(ctx, w.tx, "DELETE FROM "+quote(t.Table())+" WHERE doc_id = @doc", pgx.NamedArgs{"doc": id})
	if err != nil {
		return fmt.Errorf("delete the values: %w", err)
	}
	err = w.q.DeleteDocument(ctx, id)
	// foreign_key_violation
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == "23503" {
		return inUse()
	}
	if err != nil {
		return fmt.Errorf("delete the entry: %w", err)
	}
	if err := w.announce(ctx, eventDeleted, t, id, locales); err != nil || !wasPublished {
		return err
	}
	// No published entry links to it, or it would be in use.
	w.feed.add(t, id, false)
	return w.notify(ctx, eventDeleted, t, id, shown)
}
