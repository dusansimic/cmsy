-- +goose Up

-- The login provider of a tenant. A tenant has at most one.
CREATE TABLE platform.idps (
    id              uuid PRIMARY KEY DEFAULT uuidv7(),
    tenant_id       uuid NOT NULL UNIQUE REFERENCES platform.tenants ON DELETE CASCADE,
    preset          text NOT NULL CHECK (preset IN ('authentik', 'keycloak', 'google', 'oidc')),
    address         text NOT NULL DEFAULT '' CHECK (length(address) <= 500),
    application     text NOT NULL DEFAULT '' CHECK (length(application) <= 200),
    issuer          text NOT NULL CHECK (issuer <> '' AND length(issuer) <= 2000),
    client_id       text NOT NULL CHECK (client_id <> '' AND length(client_id) <= 500),
    -- Encrypted with a key from CMSY_SECRET_KEY.
    client_secret   bytea NOT NULL,
    button_label    text NOT NULL DEFAULT '' CHECK (length(button_label) <= 100),
    trust_emails    boolean NOT NULL DEFAULT false,
    allowed_domains text[] NOT NULL DEFAULT '{}',
    enabled         boolean NOT NULL DEFAULT false,
    updated_at      timestamptz NOT NULL,
    -- For the foreign keys of the tables below: a row can never point to the
    -- provider of another tenant.
    UNIQUE (id, tenant_id)
);

-- A user who can log in with the provider. The identity is (provider, sub).
CREATE TABLE platform.user_identities (
    idp_id     uuid NOT NULL,
    subject    text NOT NULL CHECK (subject <> '' AND length(subject) <= 255),
    tenant_id  uuid NOT NULL REFERENCES platform.tenants ON DELETE CASCADE,
    user_id    uuid NOT NULL UNIQUE,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (idp_id, subject),
    FOREIGN KEY (idp_id, tenant_id) REFERENCES platform.idps (id, tenant_id) ON DELETE CASCADE,
    -- The scope of a tenant user is the tenant. The deployment admin has
    -- another scope, so this user cannot have an identity.
    FOREIGN KEY (user_id, tenant_id) REFERENCES platform.users (id, scope) ON DELETE CASCADE
);
CREATE INDEX user_identities_tenant_idx ON platform.user_identities (tenant_id);

-- One login at the provider that is not complete. It works one time. A test
-- keeps its row, for the result.
CREATE TABLE platform.login_attempts (
    -- SHA-256 of the state parameter.
    state_hash    bytea PRIMARY KEY CHECK (length(state_hash) = 32),
    -- SHA-256 of the value in the cookie of the browser that started.
    browser_hash  bytea NOT NULL CHECK (length(browser_hash) = 32),
    tenant_id     uuid NOT NULL REFERENCES platform.tenants ON DELETE CASCADE,
    idp_id        uuid NOT NULL,
    purpose       text NOT NULL CHECK (purpose IN ('login', 'link', 'test')),
    nonce         text NOT NULL,
    pkce_verifier text NOT NULL,
    -- The user who connects the account.
    user_id       uuid,
    test_id       uuid UNIQUE,
    -- NULL until the callback of a test.
    test_result   jsonb,
    created_at    timestamptz NOT NULL,
    expires_at    timestamptz NOT NULL,
    FOREIGN KEY (idp_id, tenant_id) REFERENCES platform.idps (id, tenant_id) ON DELETE CASCADE,
    FOREIGN KEY (user_id, tenant_id) REFERENCES platform.users (id, scope) ON DELETE CASCADE,
    CHECK ((purpose = 'link') = (user_id IS NOT NULL)),
    CHECK ((purpose = 'test') = (test_id IS NOT NULL))
);
CREATE INDEX login_attempts_tenant_idx ON platform.login_attempts (tenant_id, expires_at);
CREATE INDEX login_attempts_idp_idx ON platform.login_attempts (idp_id);
CREATE INDEX login_attempts_user_idx ON platform.login_attempts (user_id) WHERE user_id IS NOT NULL;

-- True for a user from a provider that did not verify the email.
ALTER TABLE platform.users ADD COLUMN email_unverified boolean NOT NULL DEFAULT false;

ALTER TABLE platform.idps ENABLE ROW LEVEL SECURITY;
ALTER TABLE platform.idps FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant ON platform.idps TO cmsy_rt
    USING (tenant_id = current_setting('app.tenant_id')::uuid)
    WITH CHECK (tenant_id = current_setting('app.tenant_id')::uuid);
CREATE POLICY deployment ON platform.idps TO cmsy_deploy
    USING (true)
    WITH CHECK (true);

ALTER TABLE platform.user_identities ENABLE ROW LEVEL SECURITY;
ALTER TABLE platform.user_identities FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant ON platform.user_identities TO cmsy_rt
    USING (tenant_id = current_setting('app.tenant_id')::uuid)
    WITH CHECK (tenant_id = current_setting('app.tenant_id')::uuid);
CREATE POLICY deployment ON platform.user_identities TO cmsy_deploy
    USING (true)
    WITH CHECK (true);

ALTER TABLE platform.login_attempts ENABLE ROW LEVEL SECURITY;
ALTER TABLE platform.login_attempts FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant ON platform.login_attempts TO cmsy_rt
    USING (tenant_id = current_setting('app.tenant_id')::uuid)
    WITH CHECK (tenant_id = current_setting('app.tenant_id')::uuid);
CREATE POLICY deployment ON platform.login_attempts TO cmsy_deploy
    USING (true)
    WITH CHECK (true);

-- Only the deployment admin changes a provider. A tenant request reads it for
-- the login.
GRANT SELECT ON platform.idps TO cmsy_rt;
GRANT SELECT, INSERT, DELETE ON platform.idps TO cmsy_deploy;
GRANT UPDATE (preset, address, application, issuer, client_id, client_secret, button_label,
    trust_emails, allowed_domains, enabled, updated_at) ON platform.idps TO cmsy_deploy;

-- The deployment admin removes identities with the provider or on a new issuer.
GRANT SELECT, INSERT, DELETE ON platform.user_identities TO cmsy_rt;
GRANT SELECT, DELETE ON platform.user_identities TO cmsy_deploy;

GRANT SELECT, INSERT, DELETE ON platform.login_attempts TO cmsy_rt, cmsy_deploy;
GRANT UPDATE (test_result) ON platform.login_attempts TO cmsy_rt;

-- The login with a provider takes over a new email of a user.
GRANT UPDATE (email, email_unverified) ON platform.users TO cmsy_rt;
