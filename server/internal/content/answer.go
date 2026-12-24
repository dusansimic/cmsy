// The messages of the answers.

package content

import (
	"context"
	"fmt"
	"slices"
	"time"
	"uuid"

	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/gen/platformdb"
	"github.com/dusansimic/cmsy/server/internal/media"
)

var statuses = map[string]cmsyv1.EntryStatus{
	statusDraft:     cmsyv1.EntryStatus_ENTRY_STATUS_DRAFT,
	statusPublished: cmsyv1.EntryStatus_ENTRY_STATUS_PUBLISHED,
	statusChanged:   cmsyv1.EntryStatus_ENTRY_STATUS_CHANGED,
}

func statusName(status cmsyv1.EntryStatus) string {
	for name, s := range statuses {
		if s == status {
			return name
		}
	}
	return ""
}

func timestamp(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return timestamppb.New(*t)
}

// userNames reads the names of users with one query. nil IDs are skipped.
func (w *work) userNames(ctx context.Context, ids ...*uuid.UUID) (names, error) {
	var wanted []uuid.UUID
	for _, id := range ids {
		if id != nil && !slices.Contains(wanted, *id) {
			wanted = append(wanted, *id)
		}
	}
	out := names{}
	if len(wanted) == 0 {
		return out, nil
	}
	rows, err := platformdb.New(w.tx).ListUserNames(ctx, platformdb.ListUserNamesParams{
		TenantID: w.tenant.ID, Ids: wanted,
	})
	if err != nil {
		return nil, fmt.Errorf("read the names of the users: %w", err)
	}
	for _, row := range rows {
		out[row.ID] = row.Name
	}
	return out, nil
}

// names are the names of users by ID.
type names map[uuid.UUID]string

// of gives the name, or "" for a user who is not known.
func (n names) of(id *uuid.UUID) string {
	if id == nil {
		return ""
	}
	return n[*id]
}

func (w *work) summary(r entryRow, users names) *cmsyv1.EntrySummary {
	return &cmsyv1.EntrySummary{
		Id:               r.id.String(),
		TypeId:           r.typeID.String(),
		Title:            r.title,
		Status:           statuses[r.status],
		Ready:            r.ready,
		DraftLocales:     w.sorted(r.draftLanguages),
		PublishedLocales: w.sorted(r.publishedLanguages),
		UpdatedAt:        timestamppb.New(r.updatedAt),
		UpdatedByName:    users.of(r.updatedBy),
	}
}

func (w *work) versionMessage(v *version) (*cmsyv1.EntryVersion, error) {
	if v == nil {
		return nil, nil
	}
	object := func(row values) (*structpb.Struct, error) {
		out := make(map[string]any, len(row))
		for id, value := range row {
			out[id.String()] = value
		}
		return structpb.NewStruct(out)
	}
	shared, err := object(v.shared)
	if err != nil {
		return nil, err
	}
	out := &cmsyv1.EntryVersion{Shared: shared}
	for _, code := range w.languages {
		row, ok := v.locales[code]
		if !ok {
			continue
		}
		translated, err := object(row)
		if err != nil {
			return nil, err
		}
		out.Locales = append(out.Locales, &cmsyv1.LocaleValues{Locale: code, Values: translated})
	}
	return out, nil
}

// entryMessage reads the full entry. The transaction must hold the entry, so
// that the parts agree.
func (w *work) entryMessage(ctx context.Context, user caller, id uuid.UUID) (*cmsyv1.Entry, error) {
	doc, t, err := w.entry(ctx, id, forRead)
	if err != nil {
		return nil, err
	}
	versions, err := w.load(ctx, t, id, draft, published)
	if err != nil {
		return nil, err
	}
	linked := w.targets(t, versions[draft], versions[published])
	// Entries of hidden types cannot be read.
	for typeID := range linked {
		if _, ok := w.visibleType(typeID); !ok {
			delete(linked, typeID)
		}
	}
	related, err := w.summaries(ctx, linked)
	if err != nil {
		return nil, err
	}
	assets, err := media.Describe(ctx, w.tx, media.Viewer{Tenant: w.tenant, User: user.id, Editor: user.editor},
		w.types, w.languages, w.assetIDs(t, versions[draft], versions[published]))
	if err != nil {
		return nil, err
	}
	ids := []*uuid.UUID{doc.CreatedBy, doc.UpdatedBy, doc.ReadyBy, doc.ReviewNoteBy}
	for _, r := range related {
		ids = append(ids, r.updatedBy)
	}
	users, err := w.userNames(ctx, ids...)
	if err != nil {
		return nil, err
	}

	out := &cmsyv1.Entry{
		RelatedAssets:    assets,
		Id:               doc.ID.String(),
		TypeId:           t.ID.String(),
		Revision:         doc.Revision,
		Status:           statuses[doc.Status],
		CreatedAt:        timestamppb.New(doc.CreatedAt),
		CreatedByName:    users.of(doc.CreatedBy),
		UpdatedAt:        timestamppb.New(doc.UpdatedAt),
		UpdatedByName:    users.of(doc.UpdatedBy),
		FirstPublishedAt: timestamp(doc.FirstPublishedAt),
	}
	if doc.ReadyRevision != nil && *doc.ReadyRevision == doc.Revision {
		out.Ready, out.ReadyByName, out.ReadyAt = true, users.of(doc.ReadyBy), timestamp(doc.ReadyAt)
	}
	if doc.ReviewNote != nil {
		out.ReviewNote = *doc.ReviewNote
		out.ReviewNoteByName, out.ReviewNoteAt = users.of(doc.ReviewNoteBy), timestamp(doc.ReviewNoteAt)
	}
	if out.Draft, err = w.versionMessage(versions[draft]); err != nil {
		return nil, fmt.Errorf("write the draft: %w", err)
	}
	if out.Published, err = w.versionMessage(versions[published]); err != nil {
		return nil, fmt.Errorf("write the published version: %w", err)
	}
	// In a fixed order: the types, then the IDs.
	for _, typeID := range w.visibleTypes() {
		for _, target := range linked[typeID] {
			if r, ok := related[target]; ok {
				out.Related = append(out.Related, w.summary(r, users))
			}
		}
	}
	return out, nil
}
