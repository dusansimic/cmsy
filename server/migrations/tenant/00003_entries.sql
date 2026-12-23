-- +goose Up

-- The draft and publish state of an entry. The user IDs have no foreign key,
-- because the users are in the schema platform.
ALTER TABLE documents
    -- Goes up with each change of the draft.
    ADD COLUMN revision           bigint NOT NULL DEFAULT 1,
    -- changed: published, and the draft is not the same.
    ADD COLUMN status             text NOT NULL DEFAULT 'draft'
                                  CHECK (status IN ('draft', 'published', 'changed')),
    ADD COLUMN created_by         uuid,
    ADD COLUMN updated_by         uuid,
    ADD COLUMN first_published_at timestamptz,
    ADD COLUMN published_at       timestamptz,
    -- The draft is marked as ready while ready_revision is the revision. After
    -- an editor sends it back, ready_by and ready_at stay.
    ADD COLUMN ready_revision     bigint,
    ADD COLUMN ready_by           uuid,
    ADD COLUMN ready_at           timestamptz,
    ADD COLUMN review_note        text CHECK (length(review_note) <= 1000),
    ADD COLUMN review_note_by     uuid,
    ADD COLUMN review_note_at     timestamptz,
    ADD CONSTRAINT documents_published CHECK (
        (status = 'draft') = (published_at IS NULL)
        AND (published_at IS NULL OR first_published_at IS NOT NULL)),
    ADD CONSTRAINT documents_ready CHECK (
        (ready_by IS NULL) = (ready_at IS NULL)
        AND (ready_revision IS NULL OR ready_by IS NOT NULL)
        AND ready_revision <= revision),
    ADD CONSTRAINT documents_note CHECK (
        num_nulls(review_note, review_note_by, review_note_at) IN (0, 3)
        AND (review_note IS NULL OR ready_by IS NOT NULL AND ready_revision IS NULL));

-- For the lists of one type. It also does the work of the old index.
CREATE INDEX documents_list_idx ON documents (type_id, updated_at, id);
DROP INDEX documents_type_idx;
CREATE INDEX documents_ready_idx ON documents (ready_at, id) WHERE ready_revision = revision;
CREATE INDEX documents_sent_back_idx ON documents (ready_by, review_note_at, id) WHERE review_note IS NOT NULL;
