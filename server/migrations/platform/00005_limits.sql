-- +goose Up

-- A migration_version of 0 also means that the deletion of the tenant started.
-- The next start removes such a tenant.
ALTER TABLE platform.tenants
    -- Goes up with each change of the content types and the languages.
    ADD COLUMN schema_version    bigint NOT NULL DEFAULT 1,
    ADD COLUMN max_content_types integer NOT NULL DEFAULT 30 CHECK (max_content_types BETWEEN 1 AND 500),
    -- For each content type. A Postgres row has at most 8 kB, and a value of up
    -- to 23 bytes stays in the row. So more than about 330 such values do not
    -- fit.
    ADD COLUMN max_fields        integer NOT NULL DEFAULT 100 CHECK (max_fields BETWEEN 1 AND 300);

-- The deployment admin changes the limits. Only the login role changes the
-- schema version.
GRANT UPDATE (max_content_types, max_fields) ON platform.tenants TO cmsy_deploy;
