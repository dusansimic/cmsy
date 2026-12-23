// The lists of the admin pages.

package content

import (
	"context"
	"uuid"

	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/rpcerr"
	"github.com/dusansimic/cmsy/server/internal/schema"
)

// defaultPage is the number of entries of a page if the request has none.
const defaultPage = 25

// listQuery makes the query of a list request.
func (w *work) listQuery(t schema.ContentType, req *cmsyv1.ListEntriesRequest) (query, error) {
	q := query{typ: t, state: draft, languages: w.preference(""), sort: req.GetSort(), limit: defaultPage + 1}
	if req.GetPageSize() > 0 {
		q.limit = uint(req.GetPageSize()) + 1 //nolint:gosec // Positive, checked by protovalidate.
	}
	if search := req.GetSearch(); search != "" {
		q.where = append(q.where, titleContains(search))
	}
	if status := statusName(req.GetStatus()); status != "" {
		q.where = append(q.where, hasStatus(status))
	}
	// A type without languages has nothing to filter.
	if code := req.GetLocale(); code != "" && hasLanguages(t) {
		if err := w.checkLanguage(code); err != nil {
			return q, err
		}
		q.languages = w.preference(code)
		q.where = append(q.where, hasLanguage(code))
	}
	if token := req.GetPageToken(); token != "" {
		c, err := decodeCursor(token, kindOf(req.GetSort()))
		if err != nil {
			return q, err
		}
		q.after = &c
	}
	return q, nil
}

func (w *work) list(ctx context.Context, req *cmsyv1.ListEntriesRequest) (*cmsyv1.ListEntriesResponse, error) {
	typeID, err := parseID(req.GetTypeId())
	if err != nil {
		return nil, err
	}
	t, ok := w.visibleType(typeID)
	if !ok {
		return nil, rpcerr.NotFound("content type")
	}
	q, err := w.listQuery(t, req)
	if err != nil {
		return nil, err
	}
	rows, err := collect(ctx, w.tx, q.dataset(), scanEntryRow)
	if err != nil {
		return nil, err
	}
	out := &cmsyv1.ListEntriesResponse{}
	if size := int(q.limit) - 1; len(rows) > size {
		rows = rows[:size]
		last := rows[size-1]
		out.NextPageToken = cursor{
			kind: kindOf(q.sort), id: last.id, at: last.updatedAt, title: last.sortTitle,
		}.token()
	}
	ids := make([]*uuid.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.updatedBy
	}
	users, err := w.userNames(ctx, ids...)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out.Entries = append(out.Entries, w.summary(r, users))
	}
	return out, nil
}
