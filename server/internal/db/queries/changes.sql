-- The change feed. See package changes.

-- name: LockChangeCounter :exec
SELECT FROM change_counter FOR NO KEY UPDATE;

-- name: NumberChanges :exec
-- Gives the entries the next numbers, in the order of the arrays.
WITH counter AS (
    UPDATE change_counter SET last = last + cardinality(@docs::uuid[])
    RETURNING last - cardinality(@docs::uuid[]) AS before
)
INSERT INTO changes (type_id, doc_id, seq)
SELECT (@types::uuid[])[n], (@docs::uuid[])[n], counter.before + n
FROM counter, generate_series(1, cardinality(@docs::uuid[])) n
ON CONFLICT (type_id, doc_id) DO UPDATE SET seq = excluded.seq, changed_at = now();

-- name: ReadChangeCounter :one
-- A pg_restore makes the table again, with another OID.
SELECT feed_id, last, removed_through, 'change_counter'::regclass::oid::bigint AS table_oid FROM change_counter;

-- name: ListChanges :many
SELECT seq, doc_id FROM changes WHERE type_id = @type_id AND seq > @after
ORDER BY seq
LIMIT @page;

-- name: DeleteOldChanges :one
-- Removes the rows of entries that are not published and did not change since
-- the time. It gives the newest number that is gone, or 0. Lock the counter
-- first.
WITH gone AS (
    DELETE FROM changes c
    WHERE c.changed_at < @before
        AND NOT EXISTS (
            SELECT FROM documents d WHERE d.id = c.doc_id AND d.type_id = c.type_id AND d.status <> 'draft'
        )
    RETURNING c.seq
)
SELECT coalesce(max(seq), 0)::bigint FROM gone;

-- name: RaiseRemovedThrough :exec
UPDATE change_counter SET removed_through = greatest(removed_through, @seq);
