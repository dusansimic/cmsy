-- +goose Up

-- The change feed of the content API. One row for each entry that was ever
-- published. seq is the newest change of what the website can see of it.
--
-- A client of the feed keeps the number of the last change that it has. A
-- restore that brings back older numbers must be visible to it: after a
-- pg_restore, the table change_counter has another OID, and the token of the
-- client is refused. A restore of a full volume keeps the OID. After such a
-- restore, give each tenant a new feed_id:
--   UPDATE <tenant schema>.change_counter SET feed_id = uuidv4();
CREATE TABLE changes (
    -- No foreign keys: the row stays when the entry is deleted.
    type_id    uuid NOT NULL,
    doc_id     uuid NOT NULL,
    seq        bigint NOT NULL,
    changed_at timestamptz NOT NULL DEFAULT now(),
    -- The ID of a deleted entry can name an entry of another type later.
    PRIMARY KEY (type_id, doc_id),
    CONSTRAINT changes_seq_key UNIQUE (seq)
);
CREATE INDEX changes_type_idx ON changes (type_id, seq);

-- One row. last is the newest seq. A transaction that gives numbers locks the
-- row until its commit, so the order of the numbers is the order of the
-- commits. removed_through is the newest seq of a row that was removed.
CREATE TABLE change_counter (
    one             boolean PRIMARY KEY DEFAULT true CHECK (one),
    -- Names this feed. A token of another database does not fit.
    feed_id         uuid NOT NULL DEFAULT uuidv4(),
    last            bigint NOT NULL DEFAULT 0,
    removed_through bigint NOT NULL DEFAULT 0
);
INSERT INTO change_counter DEFAULT VALUES;

INSERT INTO changes (type_id, doc_id, seq)
SELECT type_id, id, row_number() OVER (ORDER BY published_at, id)
FROM documents WHERE status <> 'draft' AND type_id IS NOT NULL;
UPDATE change_counter SET last = (SELECT count(*) FROM changes);

-- For the lists of the content API, which start with the newest entry.
CREATE INDEX documents_first_published_idx ON documents (type_id, first_published_at, id);

-- +goose StatementBegin
DO $$
BEGIN
    EXECUTE format('REVOKE INSERT, DELETE ON change_counter FROM %I', current_schema());
END
$$;
-- +goose StatementEnd
