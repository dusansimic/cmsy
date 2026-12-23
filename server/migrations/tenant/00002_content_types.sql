-- +goose Up

-- The position is the order of creation.
ALTER TABLE locales
    ADD COLUMN hidden boolean NOT NULL DEFAULT false,
    ADD CONSTRAINT locales_default_visible CHECK (NOT (is_default AND hidden));

CREATE TABLE content_types (
    id          uuid PRIMARY KEY DEFAULT uuidv7(),
    kind        text NOT NULL CHECK (kind IN ('collection', 'single')),
    -- Names the tables c_{name} and l_{name}.
    name        text NOT NULL CHECK (name ~ '^[a-z][a-z0-9_]{0,39}$'),
    label       text NOT NULL CHECK (label <> '' AND length(label) <= 100),
    title_field uuid,
    preview_url text NOT NULL DEFAULT '' CHECK (length(preview_url) <= 500),
    public      boolean NOT NULL DEFAULT false,
    hidden      boolean NOT NULL DEFAULT false,
    revision    bigint NOT NULL DEFAULT 1,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT content_types_name_key UNIQUE (name)
);

CREATE TABLE fields (
    id         uuid PRIMARY KEY DEFAULT uuidv7(),
    type_id    uuid NOT NULL REFERENCES content_types ON DELETE CASCADE,
    name       text NOT NULL CHECK (name ~ '^[a-z][a-z0-9_]{0,39}$'),
    label      text NOT NULL CHECK (label <> '' AND length(label) <= 100),
    help       text NOT NULL DEFAULT '' CHECK (length(help) <= 500),
    kind       text NOT NULL CHECK (kind IN ('text', 'long_text', 'slug', 'rich_text', 'integer', 'decimal',
                   'boolean', 'date', 'date_time', 'select', 'relation')),
    required   boolean NOT NULL DEFAULT false,
    translated boolean NOT NULL DEFAULT false,
    hidden     boolean NOT NULL DEFAULT false,
    position   integer NOT NULL,
    settings   jsonb NOT NULL DEFAULT '{}',
    -- Deferred, so that two fields can swap their names.
    CONSTRAINT fields_name_key UNIQUE (type_id, name) DEFERRABLE INITIALLY DEFERRED
);

ALTER TABLE content_types
    ADD CONSTRAINT content_types_title_fk FOREIGN KEY (title_field) REFERENCES fields
    ON DELETE SET NULL DEFERRABLE INITIALLY DEFERRED;

-- One entry of a content type. Its values are in the tables of the type.
CREATE TABLE documents (
    id         uuid PRIMARY KEY DEFAULT uuidv7(),
    -- NULL: the type was deleted, and the row will be removed.
    type_id    uuid REFERENCES content_types ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX documents_type_idx ON documents (type_id);

-- The targets of relation fields that can have more than one target.
CREATE TABLE links (
    source_id uuid NOT NULL REFERENCES documents ON DELETE CASCADE,
    state     text NOT NULL CHECK (state IN ('draft', 'published')),
    field_id  uuid NOT NULL REFERENCES fields ON DELETE CASCADE,
    -- NULL for a field that is not translated.
    locale    text REFERENCES locales,
    position  integer NOT NULL,
    target_id uuid NOT NULL REFERENCES documents,
    CONSTRAINT links_position_key UNIQUE NULLS NOT DISTINCT (source_id, state, field_id, locale, position)
);
CREATE INDEX links_target_idx ON links (target_id);
CREATE INDEX links_field_idx ON links (field_id);

-- The tenant role only reads the definitions. Only the schema engine, which
-- uses the login role, writes them. The role has the name of the schema.
-- +goose StatementBegin
DO $$
BEGIN
    EXECUTE format('REVOKE INSERT, UPDATE, DELETE ON content_types, fields, locales FROM %I', current_schema());
END
$$;
-- +goose StatementEnd
