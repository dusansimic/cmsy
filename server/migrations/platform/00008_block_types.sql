-- +goose Up

-- The limit of block types. They do not count for max_content_types.
ALTER TABLE platform.tenants
    ADD COLUMN max_block_types integer NOT NULL DEFAULT 50 CHECK (max_block_types BETWEEN 1 AND 500);

GRANT UPDATE (max_block_types) ON platform.tenants TO cmsy_deploy;
