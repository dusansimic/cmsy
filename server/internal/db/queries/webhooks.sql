-- A change of a schema adds events with the deployment role, which sees the
-- rows of all tenants. So each query names the tenant.

-- name: LockWebhookCount :exec
-- One new webhook of a tenant at a time, until the transaction ends.
SELECT pg_advisory_xact_lock(hashtextextended('cmsy-webhooks-' || sqlc.arg(tenant_id)::uuid::text, 0));

-- name: ListWebhookSecrets :many
-- Of all tenants, for the check of the secret key at start.
SELECT tenant_id, secret FROM platform.webhooks;

-- name: CountWebhooks :one
SELECT count(*) FROM platform.webhooks WHERE tenant_id = $1;

-- name: InsertWebhook :one
INSERT INTO platform.webhooks (tenant_id, name, url, events, collect_seconds, enabled, secret, created_at)
VALUES (@tenant_id, @name, @url, @events, @collect_seconds, @enabled, @secret, @created_at)
RETURNING *;

-- name: ListWebhooks :many
SELECT * FROM platform.webhooks WHERE tenant_id = $1 ORDER BY id;

-- name: ListWebhookResults :many
-- The newest delivery of each webhook that is sent or failed.
SELECT w.id AS webhook_id, d.status, coalesce(d.last_attempt_at, d.created_at)::timestamptz AS at
FROM platform.webhooks w
CROSS JOIN LATERAL (
    SELECT status, last_attempt_at, created_at FROM platform.webhook_deliveries
    WHERE webhook_id = w.id AND status IN ('sent', 'failed')
    ORDER BY id DESC LIMIT 1
) d
WHERE w.tenant_id = $1;

-- name: GetWebhook :one
SELECT * FROM platform.webhooks WHERE tenant_id = $1 AND id = $2;

-- name: LockWebhook :one
-- For a change. It does not stop a change of content, which only adds rows.
SELECT * FROM platform.webhooks WHERE tenant_id = $1 AND id = $2 FOR NO KEY UPDATE;

-- name: ShareWebhook :one
-- Stops the deletion of the webhook until the end of the transaction.
SELECT * FROM platform.webhooks WHERE tenant_id = $1 AND id = $2 FOR KEY SHARE;

-- name: MatchingWebhooks :many
-- The webhooks that want an event. The lock stops their deletion, so the new
-- rows of the event can point to them.
SELECT id, collect_seconds FROM platform.webhooks
WHERE tenant_id = @tenant_id AND enabled AND @event::text = ANY(events)
ORDER BY id
FOR KEY SHARE;

-- name: UpdateWebhook :one
UPDATE platform.webhooks
SET name = @name, url = @url, events = @events, collect_seconds = @collect_seconds, enabled = @enabled,
    gone = @gone
WHERE tenant_id = @tenant_id AND id = @id
RETURNING *;

-- name: ReplaceWebhookSecret :execrows
UPDATE platform.webhooks
SET old_secret = secret, old_secret_until = @old_secret_until::timestamptz, secret = @secret
WHERE tenant_id = @tenant_id AND id = @id;

-- name: SetWebhookGone :exec
UPDATE platform.webhooks SET enabled = false, gone = true WHERE tenant_id = $1 AND id = $2;

-- name: DeleteWebhook :one
DELETE FROM platform.webhooks WHERE tenant_id = $1 AND id = $2 RETURNING name;

-- name: InsertWebhookEvent :exec
INSERT INTO platform.webhook_events (tenant_id, webhook_id, event, created_at) VALUES ($1, $2, $3, $4);

-- name: OldestWebhookEvent :one
SELECT created_at FROM platform.webhook_events WHERE tenant_id = $1 AND webhook_id = $2 ORDER BY id LIMIT 1;

-- name: ListWebhookEvents :many
-- For the list of deliveries, which shows the collection so far.
SELECT event FROM platform.webhook_events WHERE tenant_id = $1 AND webhook_id = $2 ORDER BY id LIMIT 1000;

-- name: TakeWebhookEvents :many
WITH taken AS (
    DELETE FROM platform.webhook_events WHERE tenant_id = @tenant_id AND webhook_id = @webhook_id
    RETURNING id, event
)
SELECT event FROM taken ORDER BY id;

-- name: DeleteWebhookEvents :exec
DELETE FROM platform.webhook_events WHERE tenant_id = $1 AND webhook_id = $2;

-- name: InsertDelivery :one
INSERT INTO platform.webhook_deliveries
    (tenant_id, webhook_id, status, test, events, body, created_at, next_attempt_at)
VALUES (@tenant_id, @webhook_id, 'waiting', @test, @events, @body, @created_at, @created_at)
RETURNING id;

-- name: InsertCollectingDelivery :one
-- No row means that the webhook has a collecting delivery already. If another
-- transaction ends that delivery just now, this statement waits for it.
INSERT INTO platform.webhook_deliveries (tenant_id, webhook_id, status, created_at)
VALUES (@tenant_id, @webhook_id, 'collecting', @created_at)
ON CONFLICT (webhook_id) WHERE status = 'collecting' DO NOTHING
RETURNING id;

-- name: ScheduleCollectingDelivery :exec
UPDATE platform.webhook_deliveries SET next_attempt_at = @next_attempt_at::timestamptz
WHERE tenant_id = @tenant_id AND id = @id;

-- name: CollectingDelivery :one
SELECT id FROM platform.webhook_deliveries WHERE tenant_id = $1 AND webhook_id = $2 AND status = 'collecting';

-- name: GetDelivery :one
SELECT * FROM platform.webhook_deliveries WHERE tenant_id = $1 AND id = $2;

-- name: EndCollection :execrows
UPDATE platform.webhook_deliveries SET status = 'waiting'
WHERE tenant_id = $1 AND id = $2 AND status = 'collecting';

-- name: SetDeliveryBody :exec
UPDATE platform.webhook_deliveries SET events = @events, body = @body WHERE tenant_id = @tenant_id AND id = @id;

-- name: DeleteDelivery :exec
DELETE FROM platform.webhook_deliveries WHERE tenant_id = $1 AND id = $2;

-- name: ClaimDueDeliveries :many
-- The oldest due deliveries of the tenant that no other process has now. The
-- CTE is materialized, so the limit counts one time.
WITH due AS MATERIALIZED (
    SELECT id FROM platform.webhook_deliveries
    WHERE tenant_id = @tenant_id AND status = 'waiting' AND next_attempt_at <= @now::timestamptz
        AND (claimed_until IS NULL OR claimed_until <= @now::timestamptz)
    ORDER BY next_attempt_at, id
    LIMIT @max_count
    FOR NO KEY UPDATE SKIP LOCKED
)
UPDATE platform.webhook_deliveries d SET claimed_until = @claimed_until::timestamptz
FROM due
WHERE d.tenant_id = @tenant_id AND d.id = due.id
RETURNING d.*;

-- name: FindWebhookWork :many
-- The work of all tenants, for the role cmsy_jobs. It goes from one webhook or
-- tenant to the next in an index, so its cost does not grow with the number of
-- rows that wait.
WITH RECURSIVE collected AS (
    (SELECT webhook_id, tenant_id FROM platform.webhook_events ORDER BY webhook_id LIMIT 1)
    UNION ALL
    SELECT n.webhook_id, n.tenant_id FROM collected c
    CROSS JOIN LATERAL (
        SELECT webhook_id, tenant_id FROM platform.webhook_events
        WHERE webhook_id > c.webhook_id ORDER BY webhook_id LIMIT 1
    ) n
), sending AS (
    (SELECT tenant_id FROM platform.webhook_deliveries WHERE status = 'waiting' ORDER BY tenant_id LIMIT 1)
    UNION ALL
    SELECT n.tenant_id FROM sending s
    CROSS JOIN LATERAL (
        SELECT tenant_id FROM platform.webhook_deliveries
        WHERE status = 'waiting' AND tenant_id > s.tenant_id ORDER BY tenant_id LIMIT 1
    ) n
)
-- Events without a delivery that collects them.
SELECT 'collect'::text AS work, c.tenant_id, c.webhook_id,
    '00000000-0000-0000-0000-000000000000'::uuid AS delivery_id
FROM collected c
WHERE NOT EXISTS (
    SELECT 1 FROM platform.webhook_deliveries d WHERE d.webhook_id = c.webhook_id AND d.status = 'collecting')
UNION ALL
-- Collections whose time is over.
SELECT 'end', d.tenant_id, d.webhook_id, d.id
FROM platform.webhook_deliveries d
WHERE d.status = 'collecting' AND d.next_attempt_at <= @now::timestamptz
UNION ALL
-- Tenants with a delivery to send.
SELECT 'send', s.tenant_id, '00000000-0000-0000-0000-000000000000', '00000000-0000-0000-0000-000000000000'
FROM sending s
WHERE EXISTS (
    SELECT 1 FROM platform.webhook_deliveries d
    WHERE d.tenant_id = s.tenant_id AND d.status = 'waiting' AND d.next_attempt_at <= @now::timestamptz
        AND (d.claimed_until IS NULL OR d.claimed_until <= @now::timestamptz));

-- name: ReleaseDelivery :exec
UPDATE platform.webhook_deliveries SET claimed_until = NULL
WHERE tenant_id = @tenant_id AND id = @id AND claimed_until = @claimed_until::timestamptz;

-- name: FinishAttempt :exec
-- It does nothing if the claim is not of this run any more.
UPDATE platform.webhook_deliveries
SET status = @status, attempts = attempts + 1, last_attempt_at = @last_attempt_at,
    next_attempt_at = @next_attempt_at, claimed_until = NULL, problem = @problem,
    response_status = @response_status, duration_ms = @duration_ms
WHERE tenant_id = @tenant_id AND id = @id AND claimed_until = @claimed_until::timestamptz;

-- name: FailDelivery :exec
-- For a delivery that is not sent. It is no attempt.
UPDATE platform.webhook_deliveries
SET status = 'failed', problem = @problem, next_attempt_at = NULL, claimed_until = NULL
WHERE tenant_id = @tenant_id AND id = @id;

-- name: FailWaitingDeliveries :exec
-- A delivery with a running request records its own result.
UPDATE platform.webhook_deliveries
SET status = 'failed', problem = 'webhook_off', next_attempt_at = NULL, claimed_until = NULL
WHERE tenant_id = @tenant_id AND webhook_id = @webhook_id AND status = 'waiting' AND NOT test
    AND (claimed_until IS NULL OR claimed_until <= @now::timestamptz);

-- name: ResendDelivery :execrows
UPDATE platform.webhook_deliveries
SET status = 'waiting', attempts = 0, next_attempt_at = @now::timestamptz, claimed_until = NULL, problem = '',
    response_status = 0, duration_ms = 0
WHERE tenant_id = @tenant_id AND id = @id AND status IN ('sent', 'failed');

-- name: ListDeliveries :many
SELECT * FROM platform.webhook_deliveries
WHERE tenant_id = @tenant_id AND webhook_id = @webhook_id
    AND (sqlc.narg(before)::uuid IS NULL OR id < sqlc.narg(before))
ORDER BY id DESC
LIMIT @page_size;

-- name: DeleteOldDeliveries :execrows
DELETE FROM platform.webhook_deliveries WHERE created_at < $1;

-- name: DeleteOldWebhookEvents :execrows
DELETE FROM platform.webhook_events WHERE created_at < $1;
