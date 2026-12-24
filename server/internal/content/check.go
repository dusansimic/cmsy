package content

import (
	"context"
	"errors"
	"uuid"

	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
)

// check tells what stops the publishing of the draft, in all its visible
// languages. It changes nothing.
func (w *work) check(ctx context.Context, id uuid.UUID) (*cmsyv1.CheckEntryResponse, error) {
	doc, t, err := w.entry(ctx, id, forRead)
	if err != nil {
		return nil, err
	}
	versions, err := w.load(ctx, t, id, draft)
	if err != nil {
		return nil, err
	}
	if versions[draft] == nil {
		return nil, errors.New("the entry has no draft")
	}
	// What publishing would send to the website.
	v := w.pruneVersion(t, versions[draft], live)
	var locales []string
	for _, code := range w.languages {
		if v.locales[code] != nil {
			locales = append(locales, code)
		}
	}
	taken, err := w.duplicates(ctx, t, id, locales)
	if err != nil {
		return nil, err
	}
	wrong, err := w.wrongAssets(ctx, t, v, locales)
	if err != nil {
		return nil, err
	}
	out := &cmsyv1.CheckEntryResponse{Revision: doc.Revision, Errors: append(w.validate(t, v, locales), taken...)}
	out.Errors = append(out.Errors, wrong...)

	linked := w.targets(t, v)
	for typeID := range linked {
		if _, ok := w.visibleType(typeID); !ok {
			delete(linked, typeID)
		}
	}
	rows, err := w.summaries(ctx, linked)
	if err != nil {
		return nil, err
	}
	var ids []*uuid.UUID
	for _, r := range rows {
		ids = append(ids, r.updatedBy)
	}
	users, err := w.userNames(ctx, ids...)
	if err != nil {
		return nil, err
	}
	for _, typeID := range w.visibleTypes() {
		for _, target := range linked[typeID] {
			// A link to itself is published together with the entry.
			if r, ok := rows[target]; ok && target != id && r.status == statusDraft {
				out.UnpublishedTargets = append(out.UnpublishedTargets, w.summary(r, users))
			}
		}
	}
	return out, nil
}
