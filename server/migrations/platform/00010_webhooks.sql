-- +goose Up

-- A webhook gets a POST request after content changed.
CREATE TABLE platform.webhooks (
    id               uuid PRIMARY KEY DEFAULT uuidv7(),
    tenant_id        uuid NOT NULL REFERENCES platform.tenants ON DELETE CASCADE,
    name             text NOT NULL CHECK (name <> '' AND length(name) <= 100),
    -- It can have a secret part, so it goes to no log.
    url              text NOT NULL CHECK (length(url) <= 1000),
    events           text[] NOT NULL CHECK (cardinality(events) > 0 AND events <@ ARRAY[
                         'entry.published', 'entry.unpublished', 'entry.deleted',
                         'asset.changed', 'schema.changed']::text[]),
    collect_seconds  integer NOT NULL CHECK (collect_seconds BETWEEN 0 AND 600),
    enabled          boolean NOT NULL,
    -- The receiver answered 410 Gone.
    gone             boolean NOT NULL DEFAULT false,
    -- Both secrets are encrypted with a key from CMSY_SECRET_KEY.
    secret           bytea NOT NULL,
    old_secret       bytea,
    old_secret_until timestamptz,
    created_at       timestamptz NOT NULL,
    -- For the foreign keys of the tables below: a row can never point to the
    -- webhook of another tenant.
    UNIQUE (id, tenant_id),
    CHECK ((old_secret IS NULL) = (old_secret_until IS NULL))
);
CREATE INDEX webhooks_tenant_idx ON platform.webhooks (tenant_id);

-- One request to a webhook, with all its attempts. The ID is also the header
-- "webhook-id".
CREATE TABLE platform.webhook_deliveries (
    id              uuid PRIMARY KEY DEFAULT uuidv7(),
    tenant_id       uuid NOT NULL,
    webhook_id      uuid NOT NULL,
    status          text NOT NULL CHECK (status IN ('collecting', 'waiting', 'sent', 'failed')),
    -- A test is sent one time, also if the webhook is off.
    test            boolean NOT NULL DEFAULT false,
    -- The events of the body. Empty while the delivery collects them.
    events          jsonb NOT NULL DEFAULT '[]',
    -- The bytes of the request. Each attempt sends the same ones.
    body            text NOT NULL DEFAULT '',
    attempts        integer NOT NULL DEFAULT 0,
    created_at      timestamptz NOT NULL,
    last_attempt_at timestamptz,
    -- For a collecting delivery, the end of the collection.
    next_attempt_at timestamptz,
    -- While an attempt runs. Another process does not send before it.
    claimed_until   timestamptz,
    problem         text NOT NULL DEFAULT '' CHECK (problem IN
                        ('', 'status', 'timeout', 'name', 'address', 'tls', 'connection', 'webhook_off')),
    response_status integer NOT NULL DEFAULT 0,
    duration_ms     integer NOT NULL DEFAULT 0,
    FOREIGN KEY (webhook_id, tenant_id) REFERENCES platform.webhooks (id, tenant_id) ON DELETE CASCADE
);
CREATE INDEX webhook_deliveries_webhook_idx ON platform.webhook_deliveries (webhook_id, id DESC);
-- The queue of each tenant.
CREATE INDEX webhook_deliveries_waiting_idx ON platform.webhook_deliveries (tenant_id, next_attempt_at, id)
    WHERE status = 'waiting';
-- The collections whose time is over.
CREATE INDEX webhook_deliveries_due_idx ON platform.webhook_deliveries (next_attempt_at)
    WHERE status = 'collecting';
-- One webhook has at most one delivery that collects.
CREATE UNIQUE INDEX webhook_deliveries_collecting_idx ON platform.webhook_deliveries (webhook_id)
    WHERE status = 'collecting';
-- For the daily cleanup.
CREATE INDEX webhook_deliveries_age_idx ON platform.webhook_deliveries (created_at);

-- Events that wait for a collecting delivery. A transaction only adds rows, so
-- it never waits for another transaction.
CREATE TABLE platform.webhook_events (
    id         uuid PRIMARY KEY DEFAULT uuidv7(),
    tenant_id  uuid NOT NULL,
    webhook_id uuid NOT NULL,
    event      jsonb NOT NULL,
    created_at timestamptz NOT NULL,
    FOREIGN KEY (webhook_id, tenant_id) REFERENCES platform.webhooks (id, tenant_id) ON DELETE CASCADE
);
CREATE INDEX webhook_events_webhook_idx ON platform.webhook_events (webhook_id, id);

ALTER TABLE platform.webhooks ENABLE ROW LEVEL SECURITY;
ALTER TABLE platform.webhooks FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant ON platform.webhooks TO cmsy_rt
    USING (tenant_id = current_setting('app.tenant_id')::uuid)
    WITH CHECK (tenant_id = current_setting('app.tenant_id')::uuid);
CREATE POLICY deployment ON platform.webhooks TO cmsy_deploy
    USING (true)
    WITH CHECK (true);

ALTER TABLE platform.webhook_deliveries ENABLE ROW LEVEL SECURITY;
ALTER TABLE platform.webhook_deliveries FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant ON platform.webhook_deliveries TO cmsy_rt
    USING (tenant_id = current_setting('app.tenant_id')::uuid)
    WITH CHECK (tenant_id = current_setting('app.tenant_id')::uuid);
CREATE POLICY deployment ON platform.webhook_deliveries TO cmsy_deploy
    USING (true)
    WITH CHECK (true);

ALTER TABLE platform.webhook_events ENABLE ROW LEVEL SECURITY;
ALTER TABLE platform.webhook_events FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant ON platform.webhook_events TO cmsy_rt
    USING (tenant_id = current_setting('app.tenant_id')::uuid)
    WITH CHECK (tenant_id = current_setting('app.tenant_id')::uuid);
CREATE POLICY deployment ON platform.webhook_events TO cmsy_deploy
    USING (true)
    WITH CHECK (true);

GRANT SELECT, INSERT, DELETE ON platform.webhooks, platform.webhook_deliveries, platform.webhook_events
    TO cmsy_rt;
-- A change of content locks the webhooks FOR KEY SHARE, which also needs UPDATE.
GRANT UPDATE (name, url, events, collect_seconds, enabled, gone, secret, old_secret, old_secret_until)
    ON platform.webhooks TO cmsy_rt;
GRANT UPDATE (status, events, body, attempts, last_attempt_at, next_attempt_at, claimed_until, problem,
    response_status, duration_ms) ON platform.webhook_deliveries TO cmsy_rt;

-- The deployment admin reads no content. The role cmsy_deploy only adds the
-- events of a change of a schema, and removes old rows in the daily job.
GRANT SELECT ON platform.webhooks TO cmsy_deploy;
-- For FOR KEY SHARE only.
GRANT UPDATE (name) ON platform.webhooks TO cmsy_deploy;
GRANT SELECT, INSERT, DELETE ON platform.webhook_deliveries, platform.webhook_events TO cmsy_deploy;

-- The role cmsy_jobs finds the work of all tenants, and nothing else: no
-- address, no secret, no event and no body. The work itself runs with the role
-- of the tenant.
GRANT USAGE ON SCHEMA platform TO cmsy_jobs;
GRANT SELECT (id, tenant_id, webhook_id, status, next_attempt_at, claimed_until)
    ON platform.webhook_deliveries TO cmsy_jobs;
GRANT SELECT (tenant_id, webhook_id) ON platform.webhook_events TO cmsy_jobs;
CREATE POLICY dispatcher ON platform.webhook_deliveries FOR SELECT TO cmsy_jobs USING (true);
CREATE POLICY dispatcher ON platform.webhook_events FOR SELECT TO cmsy_jobs USING (true);
