// An answer of the content API reads many entries in groups, so that large
// entries are not in memory together.

package content

import (
	"context"
	"fmt"
	"strings"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/schema"
)

const (
	// entryBytes is added to the size of each entry, for its row and its values
	// without a size.
	entryBytes = 1 << 10
	// linkSize is the size of one link after it is read.
	linkSize = 100
	// maxBatch is the largest number of entries of one group.
	maxBatch = 100
)

// Batches splits ids into groups in the same order. The stored values of one
// group have at most limit bytes together. An entry that is larger is a group of
// its own. fields are the fields that Entries will read.
func (r *Reader) Batches(
	ctx context.Context, t schema.ContentType, fields []schema.Field, ids []uuid.UUID, limit int64,
) ([][]uuid.UUID, error) {
	if len(ids) <= 1 {
		if len(ids) == 0 {
			return nil, nil
		}
		return [][]uuid.UUID{ids}, nil
	}
	sizes, err := r.sizes(ctx, t, fields, ids)
	if err != nil {
		return nil, fmt.Errorf("measure the entries: %w", err)
	}
	var out [][]uuid.UUID
	start, sum := 0, int64(0)
	for i, id := range ids {
		size := sizes[id] + entryBytes
		if i > start && (sum+size > limit || i-start == maxBatch) {
			out = append(out, ids[start:i])
			start, sum = i, 0
		}
		sum += size
	}
	return append(out, ids[start:]), nil
}

// sizes gives about how many bytes the values of each entry have. Only the
// values that can be large count. Postgres knows the length of a text without a
// read of it.
func (r *Reader) sizes(
	ctx context.Context, t schema.ContentType, fields []schema.Field, ids []uuid.UUID,
) (map[uuid.UUID]int64, error) {
	var parts []string
	add := func(table, where string, translated bool) {
		var columns []string
		for _, f := range fields {
			if f.Translated != translated || f.Linked() {
				continue
			}
			switch f.Kind {
			case schema.Text, schema.Slug, schema.LongText:
				columns = append(columns, "coalesce(octet_length("+quote(f.Name)+"), 0)")
			case schema.RichText, schema.Blocks:
				columns = append(columns, "coalesce(octet_length("+quote(f.Name)+"::text), 0)")
			}
		}
		if len(columns) > 0 {
			parts = append(parts, "SELECT doc_id, ("+strings.Join(columns, " + ")+")::bigint AS n FROM "+
				quote(table)+" WHERE doc_id = ANY(@ids) AND state = @state"+where)
		}
	}
	add(t.Table(), "", false)
	if hasLanguages(t) {
		add(t.LanguageTable(), " AND locale = ANY(@locales)", true)
	}
	for _, f := range fields {
		if f.Linked() {
			parts = append(parts, fmt.Sprintf("SELECT source_id, count(*) * %d FROM links WHERE source_id = ANY(@ids) "+
				"AND state = @state AND blocks_field_id IS NULL AND (locale IS NULL OR locale = ANY(@locales)) "+
				"GROUP BY source_id", linkSize))
			break
		}
	}
	out := map[uuid.UUID]int64{}
	if len(parts) == 0 {
		return out, nil
	}
	rows, err := r.w.tx.Query(ctx, "SELECT doc_id, sum(n)::bigint FROM ("+strings.Join(parts, " UNION ALL ")+
		") s(doc_id, n) GROUP BY doc_id", noCache,
		pgx.NamedArgs{"ids": ids, "state": string(r.state), "locales": r.codes})
	if err != nil {
		return nil, err
	}
	var (
		id   uuid.UUID
		size int64
	)
	_, err = pgx.ForEachRow(rows, []any{&id, &size}, func() error {
		out[id] = size
		return nil
	})
	return out, err
}
