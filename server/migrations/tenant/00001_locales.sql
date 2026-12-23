-- +goose Up
CREATE TABLE locales (
    -- BCP 47: language, optional script and region, then variants.
    code       text PRIMARY KEY CHECK (
        code ~ '^[a-z]{2,3}(-[A-Z][a-z]{3})?(-([A-Z]{2}|[0-9]{3}))?(-([a-z0-9]{5,8}|[0-9][a-z0-9]{3}))*$'
    ),
    name       text NOT NULL CHECK (name ~ '\S'),
    is_default boolean NOT NULL DEFAULT false,
    position   integer NOT NULL DEFAULT 0
);
-- At most one default language.
CREATE UNIQUE INDEX locales_default_idx ON locales (is_default) WHERE is_default;
