-- +goose Up

-- The tokens of the content API.
CREATE TABLE platform.api_tokens (
    id           uuid PRIMARY KEY DEFAULT uuidv7(),
    tenant_id    uuid NOT NULL REFERENCES platform.tenants ON DELETE CASCADE,
    name         text NOT NULL CHECK (name <> '' AND length(name) <= 100),
    -- preview also reads drafts.
    kind         text NOT NULL CHECK (kind IN ('published', 'preview')),
    -- SHA-256 of the full token, with its prefix.
    token_hash   bytea NOT NULL UNIQUE CHECK (length(token_hash) = 32),
    -- The last characters of the token, to find it again.
    hint         text NOT NULL CHECK (length(hint) = 4),
    created_by   uuid REFERENCES platform.users ON DELETE SET NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    expires_at   timestamptz,
    last_used_at timestamptz
);
CREATE INDEX api_tokens_tenant_idx ON platform.api_tokens (tenant_id, id);

ALTER TABLE platform.api_tokens ENABLE ROW LEVEL SECURITY;
ALTER TABLE platform.api_tokens FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant ON platform.api_tokens TO cmsy_rt
    USING (tenant_id = current_setting('app.tenant_id')::uuid)
    WITH CHECK (tenant_id = current_setting('app.tenant_id')::uuid);
-- The deployment admin reads no content, so the role cmsy_deploy has no right
-- here. A deletion of the tenant removes the rows.
GRANT SELECT, INSERT, DELETE ON platform.api_tokens TO cmsy_rt;
-- A request of the content API notes the use.
GRANT UPDATE (last_used_at) ON platform.api_tokens TO cmsy_rt;
