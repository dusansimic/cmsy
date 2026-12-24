// Package changefeed records the changes of the entries that the website can
// see. The sync requests of the content API read them.
//
// The table changes has one row for each entry that was published. A change
// gives the row a new number from one counter. The transaction holds the row of
// the counter until its end, so the order of the numbers is the order of the
// commits: a reader that saw a number cannot miss a smaller one.
//
// Nothing else locks the counter before it waits for another lock. So Record
// and Prune cannot be a part of a deadlock if they are the last step of their
// transaction.
package changefeed

import (
	"context"
	"fmt"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/gen/tenantdb"
)

// Entry is one changed entry.
type Entry struct {
	Type, ID uuid.UUID
}

// Record gives the entries of find new numbers. find runs when the counter is
// locked, so it sees all changes that have a smaller number. Call Record as the
// last step before the commit.
func Record(ctx context.Context, tx pgx.Tx, find func() ([]Entry, error)) error {
	q := tenantdb.New(tx)
	if err := q.LockChangeCounter(ctx); err != nil {
		return fmt.Errorf("lock the change counter: %w", err)
	}
	entries, err := find()
	if err != nil {
		return err
	}
	var params tenantdb.NumberChangesParams
	// One statement cannot write a row two times.
	seen := make(map[Entry]bool, len(entries))
	for _, e := range entries {
		if !seen[e] {
			seen[e] = true
			params.Types = append(params.Types, e.Type)
			params.Docs = append(params.Docs, e.ID)
		}
	}
	if len(params.Docs) == 0 {
		return nil
	}
	if err := q.NumberChanges(ctx, params); err != nil {
		return fmt.Errorf("record the changes: %w", err)
	}
	return nil
}

// Prune removes the rows of entries that are not published and did not change
// since before. A client with an older position must read all entries again.
func Prune(ctx context.Context, tx pgx.Tx, before time.Time) error {
	q := tenantdb.New(tx)
	if err := q.LockChangeCounter(ctx); err != nil {
		return fmt.Errorf("lock the change counter: %w", err)
	}
	removed, err := q.DeleteOldChanges(ctx, before)
	if err != nil {
		return fmt.Errorf("remove old changes: %w", err)
	}
	if err := q.RaiseRemovedThrough(ctx, removed); err != nil {
		return fmt.Errorf("save the change counter: %w", err)
	}
	return nil
}
