-- +goose Up

-- A file of the media library. The bytes are in S3.
CREATE TABLE assets (
    id         uuid PRIMARY KEY DEFAULT uuidv7(),
    -- The newest version in asset_versions.
    version    integer NOT NULL DEFAULT 1 CHECK (version >= 1),
    -- Goes up with each change of the asset.
    revision   bigint NOT NULL DEFAULT 1,
    -- A new version has the same kind.
    kind       text NOT NULL CHECK (kind IN ('image', 'video', 'audio', 'file')),
    focus_x    double precision NOT NULL DEFAULT 0.5 CHECK (focus_x BETWEEN 0 AND 1),
    focus_y    double precision NOT NULL DEFAULT 0.5 CHECK (focus_y BETWEEN 0 AND 1),
    created_by uuid,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
-- For the list with the newest upload first.
CREATE INDEX assets_created_idx ON assets (created_at, id);

-- One row for each file of an asset. Old versions stay, because a static website
-- uses the old address until its next build.
CREATE TABLE asset_versions (
    asset_id    uuid NOT NULL REFERENCES assets ON DELETE CASCADE,
    version     integer NOT NULL CHECK (version >= 1),
    -- Names the folder in S3. Each upload makes a new random one, so no object
    -- is written two times. Its start is also in the public address.
    file_id     uuid NOT NULL UNIQUE,
    file_name   text NOT NULL CHECK (file_name <> '' AND length(file_name) <= 200),
    mime_type   text NOT NULL CHECK (mime_type <> ''),
    size        bigint NOT NULL CHECK (size > 0),
    -- 0 means not known.
    width       integer NOT NULL DEFAULT 0,
    height      integer NOT NULL DEFAULT 0,
    resizable   boolean NOT NULL DEFAULT false,
    placeholder text NOT NULL DEFAULT '',
    uploaded_by uuid,
    created_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (asset_id, version)
);

-- The alternative texts.
CREATE TABLE asset_texts (
    asset_id uuid NOT NULL REFERENCES assets ON DELETE CASCADE,
    locale   text NOT NULL REFERENCES locales,
    text     text NOT NULL CHECK (text <> '' AND length(text) <= 500),
    PRIMARY KEY (asset_id, locale)
);

-- The files that an upload writes now. A row is committed before the file is
-- stored, and the transaction that adds the version removes it. So a row that
-- stays names a file of an upload that did not end. The daily cleanup removes
-- only the files that have a row here.
CREATE TABLE pending_uploads (
    file_id    uuid PRIMARY KEY,
    asset_id   uuid NOT NULL,
    started_at timestamptz NOT NULL DEFAULT now()
);

-- A link now points to an entry or to an asset.
ALTER TABLE links
    ALTER COLUMN target_id DROP NOT NULL,
    ADD COLUMN target_asset uuid REFERENCES assets,
    ADD CONSTRAINT links_one_target CHECK (num_nonnulls(target_id, target_asset) = 1);
CREATE INDEX links_asset_idx ON links (target_asset) WHERE target_asset IS NOT NULL;

ALTER TABLE fields
    DROP CONSTRAINT fields_kind_check,
    ADD CONSTRAINT fields_kind_check CHECK (kind IN ('text', 'long_text', 'slug', 'rich_text', 'integer',
        'decimal', 'boolean', 'date', 'date_time', 'select', 'relation', 'media'));
