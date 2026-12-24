package schema

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"uuid"

	"connectrpc.com/connect/v2"
	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/db"
	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/gen/tenantdb"
	"github.com/dusansimic/cmsy/server/internal/rpcerr"
)

// maxLocales is the largest number of languages of a tenant.
const maxLocales = 50

// Locale is one content language.
type Locale = tenantdb.Locale

// Locales returns the languages: the default first, then in the order in which
// they were added.
func (e Engine) Locales(ctx context.Context, tenant db.Tenant) ([]Locale, error) {
	var locales []Locale
	err := e.db.InTenantSchema(ctx, tenant, func(tx pgx.Tx, _ int64) error {
		var err error
		locales, err = tenantdb.New(tx).ListLocales(ctx)
		return err
	})
	return locales, err
}

func checkLocaleName(name string) error {
	if !validText(name, 1, maxLabel) || strings.TrimSpace(name) == "" {
		return rpcerr.Invalid("the name of the language is wrong")
	}
	return nil
}

func findLocale(ctx context.Context, q *tenantdb.Queries, code string) (Locale, error) {
	// The code can have any bytes.
	if !db.ValidLocale(code) {
		return Locale{}, rpcerr.NotFound("language")
	}
	locale, err := q.GetLocale(ctx, code)
	if errors.Is(err, pgx.ErrNoRows) {
		return Locale{}, rpcerr.NotFound("language")
	}
	if err != nil {
		return Locale{}, fmt.Errorf("find the language: %w", err)
	}
	return locale, nil
}

func defaultLocale(code, message string) error {
	return failed(cmsyv1.ErrorReason_ERROR_REASON_DEFAULT_LOCALE, code, message)
}

func localeEvent(action string, l Locale) db.SchemaEvent {
	return db.SchemaEvent{Action: action, Details: map[string]string{
		"code": l.Code, "name": l.Name,
		"default": strconv.FormatBool(l.IsDefault), "hidden": strconv.FormatBool(l.Hidden),
	}}
}

// AddLocale adds a language.
func (e Engine) AddLocale(ctx context.Context, tenant db.Tenant, code, name string) (locale Locale, err error) {
	ctx, done := within(ctx, e.changeTimeout)
	defer done(&err)
	if !db.ValidLocale(code) {
		return Locale{}, rpcerr.Invalid("this is not a language code such as en, sr-Latn or de-CH")
	}
	if err := checkLocaleName(name); err != nil {
		return Locale{}, err
	}
	err = e.db.ChangeSchema(ctx, tenant, func(tx pgx.Tx, _ db.Tenant) (db.SchemaEvent, error) {
		q := tenantdb.New(tx)
		all, err := q.ListLocales(ctx)
		if err != nil {
			return db.SchemaEvent{}, err
		}
		if slices.ContainsFunc(all, func(l Locale) bool { return l.Code == code }) {
			return db.SchemaEvent{}, nameTaken(code)
		}
		if len(all) >= maxLocales {
			return db.SchemaEvent{}, limitReached(code, "the tenant has the maximum number of languages")
		}
		locale, err = q.AddLocale(ctx, tenantdb.AddLocaleParams{Code: code, Name: name})
		return localeEvent("locale.added", locale), err
	})
	return locale, err
}

// UpdateLocale changes the name, and hides or shows the language. A nil value
// does not change, so an old page cannot undo the change of another user.
func (e Engine) UpdateLocale(
	ctx context.Context, tenant db.Tenant, code string, name *string, hidden *bool,
) (locale Locale, err error) {
	ctx, done := within(ctx, e.changeTimeout)
	defer done(&err)
	if name == nil && hidden == nil {
		return Locale{}, rpcerr.Invalid("there is nothing to change")
	}
	if name != nil {
		if err := checkLocaleName(*name); err != nil {
			return Locale{}, err
		}
	}
	err = e.db.ChangeSchema(ctx, tenant, func(tx pgx.Tx, _ db.Tenant) (db.SchemaEvent, error) {
		q := tenantdb.New(tx)
		current, err := findLocale(ctx, q, code)
		if err != nil {
			return db.SchemaEvent{}, err
		}
		next := tenantdb.UpdateLocaleParams{Code: code, Name: current.Name, Hidden: current.Hidden}
		if name != nil {
			next.Name = *name
		}
		if hidden != nil {
			next.Hidden = *hidden
		}
		if current.IsDefault && next.Hidden {
			return db.SchemaEvent{}, defaultLocale(code, "the default language cannot be hidden")
		}
		locale, err = q.UpdateLocale(ctx, next)
		if err == nil && current.Hidden && !next.Hidden {
			err = markShownLocale(ctx, tx, code)
		}
		return localeEvent("locale.changed", locale), err
	})
	return locale, err
}

// SetDefaultLocale selects another visible language as the default.
func (e Engine) SetDefaultLocale(ctx context.Context, tenant db.Tenant, code string) (err error) {
	ctx, done := within(ctx, e.changeTimeout)
	defer done(&err)
	return e.db.ChangeSchema(ctx, tenant, func(tx pgx.Tx, _ db.Tenant) (db.SchemaEvent, error) {
		q := tenantdb.New(tx)
		locale, err := findLocale(ctx, q, code)
		if err != nil {
			return db.SchemaEvent{}, err
		}
		if locale.Hidden {
			return db.SchemaEvent{}, defaultLocale(code, "a hidden language cannot be the default")
		}
		if err := q.ClearDefaultLocale(ctx); err != nil {
			return db.SchemaEvent{}, err
		}
		locale.IsDefault = true
		return localeEvent("locale.changed", locale), q.SetDefaultLocale(ctx, code)
	})
}

// translatedTables calls fn with the language table of each type that has one,
// also of hidden types.
func translatedTables(ctx context.Context, tx pgx.Tx, fn func(base, lang string) error) error {
	types, err := Load(ctx, tx)
	if err != nil {
		return err
	}
	for _, t := range types {
		if !t.Translated() {
			continue
		}
		if err := fn(quote(baseName(t.Name)), quote(langName(t.Name))); err != nil {
			return err
		}
	}
	return nil
}

// PlanLocaleDeletion tells how many entries have a translation in the language.
func (e Engine) PlanLocaleDeletion(ctx context.Context, tenant db.Tenant, code string) (entries int64, err error) {
	err = e.db.InTenantSchema(ctx, tenant, func(tx pgx.Tx, _ int64) error {
		if _, err := findLocale(ctx, tenantdb.New(tx), code); err != nil {
			return err
		}
		// An entry is in one type only, so the numbers add up.
		return translatedTables(ctx, tx, func(_, lang string) error {
			n, err := count(ctx, tx, statement{
				sql:  "SELECT count(DISTINCT doc_id) FROM " + lang + " WHERE locale = @locale",
				args: pgx.NamedArgs{"locale": code},
			})
			entries += n
			return err
		})
	})
	return entries, err
}

// DeleteLocale removes a hidden language and all its translations permanently.
// A published entry that then has no language is not published any more. confirm
// is the code of the language. Only an admin can call it.
func (e Engine) DeleteLocale(ctx context.Context, tenant db.Tenant, code, confirm string) (err error) {
	ctx, done := within(ctx, e.changeTimeout)
	defer done(&err)
	return e.db.ChangeSchema(ctx, tenant, func(tx pgx.Tx, _ db.Tenant) (db.SchemaEvent, error) {
		var event db.SchemaEvent
		q := tenantdb.New(tx)
		locale, err := findLocale(ctx, q, code)
		if err != nil {
			return event, err
		}
		if locale.IsDefault {
			return event, defaultLocale(code, "the default language cannot be deleted")
		}
		if !locale.Hidden {
			return event, failed(cmsyv1.ErrorReason_ERROR_REASON_NOT_HIDDEN, code,
				"hide the language before you delete it")
		}
		if confirm != code {
			return event, rpcerr.About(connect.CodeInvalidArgument,
				cmsyv1.ErrorReason_ERROR_REASON_NAME_MISMATCH, code, "the code does not match the language")
		}

		var unpublished []uuid.UUID
		err = translatedTables(ctx, tx, func(base, lang string) error {
			args := pgx.NamedArgs{"locale": code}
			rows, err := tx.Query(ctx, "DELETE FROM "+lang+" WHERE locale = @locale RETURNING doc_id, state",
				noCache, args)
			if err != nil {
				return err
			}
			var (
				id        uuid.UUID
				state     string
				published []uuid.UUID
			)
			_, err = pgx.ForEachRow(rows, []any{&id, &state}, func() error {
				if state == "published" {
					published = append(published, id)
				}
				return nil
			})
			if err != nil || len(published) == 0 {
				return err
			}
			rows, err = tx.Query(ctx, fmt.Sprintf(`DELETE FROM %s c WHERE c.state = 'published' AND c.doc_id = ANY(@ids)
	AND NOT EXISTS (SELECT FROM %s l WHERE l.doc_id = c.doc_id AND l.state = 'published')
	RETURNING c.doc_id`, base, lang), noCache, pgx.NamedArgs{"ids": published})
			if err != nil {
				return err
			}
			removed, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
			unpublished = append(unpublished, removed...)
			return err
		})
		if err != nil {
			return event, fmt.Errorf("delete the translations: %w", err)
		}
		if err := q.DeleteLocaleAssetTexts(ctx, code); err != nil {
			return event, fmt.Errorf("delete the texts of the assets: %w", err)
		}
		if err := q.DeleteLocaleLinks(ctx, &code); err != nil {
			return event, fmt.Errorf("delete the links: %w", err)
		}
		// Links of shared fields of the entries that are not published any more.
		if err := q.DeletePublishedLinks(ctx, unpublished); err != nil {
			return event, fmt.Errorf("delete the links: %w", err)
		}
		if err := q.MarkDrafts(ctx, unpublished); err != nil {
			return event, fmt.Errorf("change the status of the entries: %w", err)
		}
		if err := q.DeleteLocale(ctx, code); err != nil {
			return event, fmt.Errorf("delete the language: %w", err)
		}
		return localeEvent("locale.deleted", locale), nil
	})
}
