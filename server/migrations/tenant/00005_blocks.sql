-- +goose Up

-- A block type is a row of content_types without tables. Its blocks are JSON in
-- a column of the kind blocks.
ALTER TABLE content_types
    DROP CONSTRAINT content_types_kind_check,
    ADD CONSTRAINT content_types_kind_check CHECK (kind IN ('collection', 'single', 'block'));

ALTER TABLE fields
    DROP CONSTRAINT fields_kind_check,
    ADD CONSTRAINT fields_kind_check CHECK (kind IN ('text', 'long_text', 'slug', 'rich_text', 'integer',
        'decimal', 'boolean', 'date', 'date_time', 'select', 'relation', 'media', 'blocks'));

-- links also has the references inside rich texts and blocks. field_id is the
-- innermost field. For a reference inside a block, block_id is the innermost
-- block and blocks_field_id is the blocks field of the entry.
ALTER TABLE links
    ADD COLUMN block_id uuid,
    ADD COLUMN blocks_field_id uuid REFERENCES fields ON DELETE CASCADE,
    ADD CONSTRAINT links_block CHECK ((block_id IS NULL) = (blocks_field_id IS NULL)),
    DROP CONSTRAINT links_position_key,
    ADD CONSTRAINT links_position_key UNIQUE NULLS NOT DISTINCT
        (source_id, state, field_id, locale, blocks_field_id, block_id, position);
CREATE INDEX links_blocks_field_idx ON links (blocks_field_id) WHERE blocks_field_id IS NOT NULL;
