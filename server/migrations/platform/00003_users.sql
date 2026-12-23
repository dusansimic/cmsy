-- +goose Up

-- A row with tenant_id NULL belongs to the deployment.
--
-- "scope" is tenant_id with a fixed value for NULL. A child table points to
-- users (id, scope), so a row can never point to a user of another tenant. A
-- foreign key on (user_id, tenant_id) cannot do that: it does not check a row
-- with tenant_id NULL.
CREATE TABLE platform.users (
    id            uuid PRIMARY KEY DEFAULT uuidv7(),
    tenant_id     uuid REFERENCES platform.tenants ON DELETE CASCADE,
    scope         uuid NOT NULL GENERATED ALWAYS AS
                  (coalesce(tenant_id, '00000000-0000-0000-0000-000000000000')) STORED,
    email         text NOT NULL
                  CHECK (email = lower(email) AND length(email) <= 254 AND position('@' IN email) > 1),
    name          text NOT NULL CHECK (name <> '' AND length(name) <= 200),
    role          text NOT NULL CHECK (role IN ('writer', 'editor', 'admin', 'deployment_admin')),
    status        text NOT NULL CHECK (status IN ('pending', 'active', 'disabled', 'rejected')),
    -- NULL for a user who logs in only with a provider.
    password_hash text,
    created_at    timestamptz NOT NULL DEFAULT now(),
    last_login_at timestamptz,
    CHECK ((role = 'deployment_admin') = (tenant_id IS NULL)),
    UNIQUE NULLS NOT DISTINCT (tenant_id, email),
    UNIQUE (id, scope)
);
-- One installation has one deployment admin, also when two setups run at once.
CREATE UNIQUE INDEX users_deployment_admin_idx ON platform.users ((true)) WHERE tenant_id IS NULL;

-- One-time links. A used link is deleted.
CREATE TABLE platform.invites (
    id         uuid PRIMARY KEY DEFAULT uuidv7(),
    purpose    text NOT NULL CHECK (purpose IN ('setup', 'invite', 'password_reset')),
    tenant_id  uuid REFERENCES platform.tenants ON DELETE CASCADE,
    scope      uuid NOT NULL GENERATED ALWAYS AS
               (coalesce(tenant_id, '00000000-0000-0000-0000-000000000000')) STORED,
    email      text CHECK (email = lower(email) AND length(email) <= 254),
    name       text NOT NULL DEFAULT '' CHECK (length(name) <= 200),
    role       text CHECK (role IN ('writer', 'editor', 'admin')),
    -- The user of a password reset.
    user_id    uuid,
    -- SHA-256 of the token in the link.
    token_hash bytea NOT NULL UNIQUE CHECK (length(token_hash) = 32),
    -- NULL for a link that the server or a command made.
    created_by uuid REFERENCES platform.users ON DELETE SET NULL,
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    FOREIGN KEY (user_id, scope) REFERENCES platform.users (id, scope) ON DELETE CASCADE,
    CHECK (CASE purpose
        WHEN 'setup' THEN tenant_id IS NULL AND user_id IS NULL
        WHEN 'invite' THEN tenant_id IS NOT NULL AND user_id IS NULL AND email IS NOT NULL AND role IS NOT NULL
        ELSE user_id IS NOT NULL
    END)
);
-- A new invite for an email replaces the old one.
CREATE UNIQUE INDEX invites_email_idx ON platform.invites (tenant_id, email) WHERE purpose = 'invite';
CREATE INDEX invites_tenant_idx ON platform.invites (tenant_id);
CREATE INDEX invites_user_idx ON platform.invites (user_id) WHERE user_id IS NOT NULL;

CREATE TABLE platform.sessions (
    -- SHA-256 of the token in the cookie.
    token_hash   bytea PRIMARY KEY CHECK (length(token_hash) = 32),
    -- Names the session in the UI. It gives no access.
    id           uuid NOT NULL UNIQUE DEFAULT uuidv7(),
    tenant_id    uuid REFERENCES platform.tenants ON DELETE CASCADE,
    scope        uuid NOT NULL GENERATED ALWAYS AS
                 (coalesce(tenant_id, '00000000-0000-0000-0000-000000000000')) STORED,
    user_id      uuid NOT NULL,
    created_at   timestamptz NOT NULL,
    last_used_at timestamptz NOT NULL,
    expires_at   timestamptz NOT NULL,
    user_agent   text NOT NULL,
    ip           text NOT NULL,
    FOREIGN KEY (user_id, scope) REFERENCES platform.users (id, scope) ON DELETE CASCADE
);
CREATE INDEX sessions_user_idx ON platform.sessions (user_id);
CREATE INDEX sessions_tenant_idx ON platform.sessions (tenant_id);

ALTER TABLE platform.audit_log
    ADD COLUMN actor_kind    text NOT NULL DEFAULT 'system'
                             CHECK (actor_kind IN ('system', 'user', 'deployment_admin')),
    -- No foreign key: the event stays when the user is gone.
    ADD COLUMN actor_user_id uuid,
    -- The name or email of the actor at that time.
    ADD COLUMN actor_name    text NOT NULL DEFAULT '';
-- The pages of the audit log use the order of the IDs.
DROP INDEX platform.audit_log_tenant_time_idx;
CREATE INDEX audit_log_tenant_id_idx ON platform.audit_log (tenant_id, id DESC);

ALTER TABLE platform.users ENABLE ROW LEVEL SECURITY;
ALTER TABLE platform.users FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant ON platform.users TO cmsy_rt
    USING (tenant_id = current_setting('app.tenant_id')::uuid)
    WITH CHECK (tenant_id = current_setting('app.tenant_id')::uuid);
CREATE POLICY deployment ON platform.users TO cmsy_deploy
    USING (true)
    WITH CHECK (true);

ALTER TABLE platform.invites ENABLE ROW LEVEL SECURITY;
ALTER TABLE platform.invites FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant ON platform.invites TO cmsy_rt
    USING (tenant_id = current_setting('app.tenant_id')::uuid)
    WITH CHECK (tenant_id = current_setting('app.tenant_id')::uuid);
CREATE POLICY deployment ON platform.invites TO cmsy_deploy
    USING (true)
    WITH CHECK (true);

ALTER TABLE platform.sessions ENABLE ROW LEVEL SECURITY;
ALTER TABLE platform.sessions FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant ON platform.sessions TO cmsy_rt
    USING (tenant_id = current_setting('app.tenant_id')::uuid)
    WITH CHECK (tenant_id = current_setting('app.tenant_id')::uuid);
CREATE POLICY deployment ON platform.sessions TO cmsy_deploy
    USING (true)
    WITH CHECK (true);

-- An accepted invite, or a change of the login provider, removes a user who
-- only asked for access. The policy limits the right to delete to such users. A
-- tenant deletion removes all its users.
CREATE POLICY never_logged_in ON platform.users AS RESTRICTIVE FOR DELETE TO cmsy_rt, cmsy_deploy
    USING (status IN ('pending', 'rejected') AND last_login_at IS NULL);

GRANT SELECT, INSERT ON platform.users TO cmsy_rt, cmsy_deploy;
GRANT DELETE ON platform.users TO cmsy_rt, cmsy_deploy;
GRANT UPDATE (name, role, status, password_hash, last_login_at) ON platform.users TO cmsy_rt, cmsy_deploy;
GRANT SELECT, INSERT, DELETE ON platform.invites TO cmsy_rt, cmsy_deploy;
GRANT SELECT, INSERT, DELETE ON platform.sessions TO cmsy_rt, cmsy_deploy;
GRANT UPDATE (last_used_at) ON platform.sessions TO cmsy_rt, cmsy_deploy;
-- The deployment admin can rename a tenant.
GRANT UPDATE (slug, name) ON platform.tenants TO cmsy_deploy;
