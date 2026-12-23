-- +goose Up

-- Roles belong to the full Postgres server, so another database can have made
-- them already.
-- +goose StatementBegin
DO $$
DECLARE
    new_role text;
BEGIN
    FOREACH new_role IN ARRAY ARRAY['cmsy_rt', 'cmsy_deploy'] LOOP
        BEGIN
            EXECUTE format('CREATE ROLE %I NOLOGIN', new_role);
        EXCEPTION WHEN duplicate_object OR unique_violation THEN
            NULL;
        END;
        -- The creator gets only the admin option. SET lets the login role
        -- switch to the role. Without INHERIT it does not get the rights of the
        -- role by accident.
        EXECUTE format('GRANT %I TO CURRENT_USER WITH INHERIT FALSE, SET TRUE', new_role);
    END LOOP;
END
$$;
-- +goose StatementEnd

-- No row-level security: the server finds the slug before it knows the tenant.
CREATE TABLE platform.tenants (
    id                uuid PRIMARY KEY DEFAULT uuidv7(),
    -- Names the schema, the role and the S3 folder. It never changes.
    key               text NOT NULL UNIQUE CHECK (key ~ '^[a-z0-9]{10}$'),
    slug              text NOT NULL UNIQUE
                      CHECK (length(slug) <= 63 AND slug ~ '^[a-z0-9]+(-[a-z0-9]+)*$'),
    name              text NOT NULL CHECK (name ~ '\S' AND length(name) <= 200),
    -- The newest tenant migration that is complete. 0 means that the tenant was
    -- never online.
    migration_version bigint NOT NULL DEFAULT 0,
    created_at        timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE platform.audit_log (
    id         uuid PRIMARY KEY DEFAULT uuidv7(),
    -- NULL is an event of the deployment.
    tenant_id  uuid REFERENCES platform.tenants ON DELETE CASCADE,
    action     text NOT NULL CHECK (action <> ''),
    details    jsonb NOT NULL DEFAULT '{}',
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX audit_log_tenant_time_idx ON platform.audit_log (tenant_id, created_at DESC);

ALTER TABLE platform.audit_log ENABLE ROW LEVEL SECURITY;
ALTER TABLE platform.audit_log FORCE ROW LEVEL SECURITY;

-- No missing_ok in current_setting: code that forgets the tenant step must get
-- an error, not an empty result.
CREATE POLICY tenant ON platform.audit_log TO cmsy_rt
    USING (tenant_id = current_setting('app.tenant_id')::uuid)
    WITH CHECK (tenant_id = current_setting('app.tenant_id')::uuid);
CREATE POLICY deployment ON platform.audit_log TO cmsy_deploy
    USING (true)
    WITH CHECK (true);

-- Each tenant role gets the rights of cmsy_rt. The audit log is append-only.
GRANT USAGE ON SCHEMA platform TO cmsy_rt, cmsy_deploy;
GRANT SELECT ON platform.tenants TO cmsy_rt, cmsy_deploy;
GRANT SELECT, INSERT ON platform.audit_log TO cmsy_rt, cmsy_deploy;
