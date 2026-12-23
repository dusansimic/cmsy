// The review of drafts.

package content

import (
	"context"
	"fmt"
	"time"
	"uuid"

	"connectrpc.com/connect/v2"

	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/gen/tenantdb"
	"github.com/dusansimic/cmsy/server/internal/rpcerr"
)

// reviewPage is the number of items of one page of the review lists.
const reviewPage = 50

// ready tells if the current draft is marked.
func ready(doc tenantdb.Document) bool {
	return doc.ReadyRevision != nil && *doc.ReadyRevision == doc.Revision
}

// setReady marks the draft, or removes the mark. A request for the state that
// the draft has already changes nothing.
func (w *work) setReady(ctx context.Context, user, id uuid.UUID, revision int64, mark bool) error {
	doc, _, err := w.changedEntry(ctx, id, revision)
	if err != nil || ready(doc) == mark {
		return err
	}
	if mark {
		err = w.q.MarkReady(ctx, tenantdb.MarkReadyParams{ID: id, UserID: user})
	} else {
		err = w.q.RemoveReady(ctx, id)
	}
	if err != nil {
		return fmt.Errorf("save the mark: %w", err)
	}
	return nil
}

func (w *work) sendBack(ctx context.Context, user, id uuid.UUID, revision int64, note string) error {
	doc, _, err := w.changedEntry(ctx, id, revision)
	if err != nil {
		return err
	}
	if !ready(doc) {
		return rpcerr.New(connect.CodeFailedPrecondition, cmsyv1.ErrorReason_ERROR_REASON_NOT_READY,
			"the draft is not marked as ready for review")
	}
	if err := w.q.SendBack(ctx, tenantdb.SendBackParams{ID: id, UserID: user, Note: note}); err != nil {
		return fmt.Errorf("send the entry back: %w", err)
	}
	return nil
}

// reviewItems makes the items of a page of entries. notes adds the notes.
func (w *work) reviewItems(ctx context.Context, docs []tenantdb.Document, notes bool) ([]*cmsyv1.ReviewItem, error) {
	ids := map[uuid.UUID][]uuid.UUID{}
	for _, doc := range docs {
		if doc.TypeID != nil {
			ids[*doc.TypeID] = append(ids[*doc.TypeID], doc.ID)
		}
	}
	rows, err := w.summaries(ctx, ids)
	if err != nil {
		return nil, err
	}
	var wanted []*uuid.UUID
	for _, doc := range docs {
		wanted = append(wanted, doc.UpdatedBy, doc.ReadyBy, doc.ReviewNoteBy)
	}
	users, err := w.userNames(ctx, wanted...)
	if err != nil {
		return nil, err
	}
	var out []*cmsyv1.ReviewItem
	for _, doc := range docs {
		// An entry can be deleted in the meantime.
		r, ok := rows[doc.ID]
		if !ok {
			continue
		}
		item := &cmsyv1.ReviewItem{
			Entry:       w.summary(r, users),
			ReadyByName: users.of(doc.ReadyBy),
			ReadyAt:     timestamp(doc.ReadyAt),
		}
		if notes && doc.ReviewNote != nil {
			item.Note = *doc.ReviewNote
			item.NoteByName, item.NoteAt = users.of(doc.ReviewNoteBy), timestamp(doc.ReviewNoteAt)
		}
		out = append(out, item)
	}
	return out, nil
}

// listReady gives a page of the marked drafts, the oldest mark first.
func (w *work) listReady(ctx context.Context, token string) ([]*cmsyv1.ReviewItem, string, error) {
	after := cursor{kind: cursorReady}
	if token != "" {
		c, err := decodeCursor(token, cursorReady)
		if err != nil {
			return nil, "", err
		}
		after = c
	}
	docs, err := w.q.ListReady(ctx, tenantdb.ListReadyParams{
		Types: w.visibleTypes(), AfterAt: after.at, AfterID: after.id, Page: reviewPage + 1,
	})
	if err != nil {
		return nil, "", fmt.Errorf("list the drafts: %w", err)
	}
	next := ""
	if len(docs) > reviewPage {
		docs = docs[:reviewPage]
		last := docs[len(docs)-1]
		next = cursor{kind: cursorReady, at: *last.ReadyAt, id: last.ID}.token()
	}
	items, err := w.reviewItems(ctx, docs, false)
	return items, next, err
}

// listSentBack gives a page of the drafts that the user marked and an editor
// sent back, the newest note first.
func (w *work) listSentBack(ctx context.Context, user uuid.UUID, token string) ([]*cmsyv1.ReviewItem, string, error) {
	before := cursor{at: time.Date(9999, time.January, 1, 0, 0, 0, 0, time.UTC)}
	if token != "" {
		c, err := decodeCursor(token, cursorSentBack)
		if err != nil {
			return nil, "", err
		}
		before = c
	}
	docs, err := w.q.ListSentBack(ctx, tenantdb.ListSentBackParams{
		UserID: user, Types: w.visibleTypes(), BeforeAt: before.at, BeforeID: before.id, Page: reviewPage + 1,
	})
	if err != nil {
		return nil, "", fmt.Errorf("list the drafts: %w", err)
	}
	next := ""
	if len(docs) > reviewPage {
		docs = docs[:reviewPage]
		last := docs[len(docs)-1]
		next = cursor{kind: cursorSentBack, at: *last.ReviewNoteAt, id: last.ID}.token()
	}
	items, err := w.reviewItems(ctx, docs, true)
	return items, next, err
}

func (w *work) counts(ctx context.Context, user uuid.UUID, editor bool) (*cmsyv1.GetReviewCountsResponse, error) {
	out := &cmsyv1.GetReviewCountsResponse{}
	var err error
	if editor {
		if out.Ready, err = w.q.CountReady(ctx, w.visibleTypes()); err != nil {
			return nil, fmt.Errorf("count the drafts: %w", err)
		}
	}
	out.SentBack, err = w.q.CountSentBack(ctx, tenantdb.CountSentBackParams{UserID: user, Types: w.visibleTypes()})
	if err != nil {
		return nil, fmt.Errorf("count the drafts: %w", err)
	}
	return out, nil
}
