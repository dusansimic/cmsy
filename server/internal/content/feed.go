// The entries that a change of the website puts into the change feed.

package content

import (
	"context"
	"uuid"

	"github.com/doug-martin/goqu/v9"
	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/changefeed"
	"github.com/dusansimic/cmsy/server/internal/schema"
)

// feed collects the entries of one transaction for the change feed.
type feed struct {
	changed []changefeed.Entry
	// moved are the changed entries that can be shown in other languages than
	// before. The entries that link to them change with them, because a
	// relation shows only visible targets.
	moved []changefeed.Entry
}

// add records that the website sees another entry than before.
func (f *feed) add(t schema.ContentType, id uuid.UUID, moved bool) {
	e := changefeed.Entry{Type: t.ID, ID: id}
	f.changed = append(f.changed, e)
	if moved {
		f.moved = append(f.moved, e)
	}
}

// record writes the change feed. It must be the last step of the transaction.
func (w *work) record(ctx context.Context) error {
	if len(w.feed.changed) == 0 {
		return nil
	}
	return changefeed.Record(ctx, w.tx, func() ([]changefeed.Entry, error) {
		out := w.feed.changed
		for _, e := range w.feed.moved {
			linkers, err := w.publishedLinkers(ctx, e)
			if err != nil {
				return nil, err
			}
			out = append(out, linkers...)
		}
		return out, nil
	})
}

// publishedLinkers gives the published entries that link to the entry.
func (w *work) publishedLinkers(ctx context.Context, e changefeed.Entry) ([]changefeed.Entry, error) {
	t, ok := w.typ(e.Type)
	if !ok {
		return nil, nil
	}
	ds := postgres.From(w.linksTo(t, e.ID).As("u")).
		Join(goqu.T("documents").As(documentAlias), goqu.On(
			goqu.T(documentAlias).Col("id").Eq(goqu.T("u").Col("doc_id")),
		)).
		Select(goqu.T(documentAlias).Col("type_id"), goqu.T("u").Col("doc_id")).
		Distinct().
		Where(goqu.T("u").Col("state").Eq(string(published)), goqu.T(documentAlias).Col("type_id").IsNotNull()).
		// Always the same order of numbers.
		Order(goqu.T("u").Col("doc_id").Asc())
	return collect(ctx, w.tx, ds, func(row pgx.CollectableRow) (x changefeed.Entry, err error) {
		err = row.Scan(&x.Type, &x.ID)
		return x, err
	})
}
