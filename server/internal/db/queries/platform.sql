-- name: EnterTenant :one
-- Sets the role and the tenant for the current transaction. No row means that
-- the tenant does not exist, and then nothing is set.
SELECT migration_version,
    set_config('role', @schema_name::text, true) AS role,
    set_config('app.tenant_id', id::text, true) AS tenant_id,
    set_config('search_path', @schema_name::text, true) AS search_path
FROM platform.tenants
WHERE id = @id AND key = @key;

-- name: GetTenantBySlug :one
SELECT * FROM platform.tenants WHERE slug = $1;

-- name: ListTenants :many
SELECT * FROM platform.tenants ORDER BY slug;

-- name: InsertTenant :one
INSERT INTO platform.tenants (key, slug, name) VALUES ($1, $2, $3) RETURNING *;

-- name: SetTenantMigrationVersion :exec
UPDATE platform.tenants SET migration_version = $2 WHERE id = $1;

-- name: ListOutdatedTenants :many
SELECT id, key FROM platform.tenants
WHERE migration_version > 0 AND migration_version < @newest
ORDER BY key;

-- name: ListUnfinishedTenants :many
SELECT id, key FROM platform.tenants WHERE migration_version = 0 ORDER BY key;

-- name: GetUnfinishedTenant :one
SELECT key FROM platform.tenants WHERE id = $1 AND migration_version = 0;

-- name: DeleteUnfinishedTenant :one
DELETE FROM platform.tenants WHERE id = $1 AND migration_version = 0 RETURNING key;

-- name: GetTenant :one
SELECT * FROM platform.tenants WHERE id = $1;

-- name: UpdateTenant :one
UPDATE platform.tenants SET slug = @slug, name = @name WHERE id = @id RETURNING *;

-- name: InsertAuditEvent :exec
INSERT INTO platform.audit_log (tenant_id, action, details, actor_kind, actor_user_id, actor_name)
VALUES ($1, $2, $3, $4, $5, $6);

-- name: ListAuditEvents :many
-- A NULL tenant_id gives the events of the deployment. A NULL before gives the
-- newest events. The deployment also sees the start and the new names of the
-- tenants, because it does not look into the log of each tenant for them.
SELECT * FROM platform.audit_log
WHERE (tenant_id IS NOT DISTINCT FROM sqlc.narg(tenant_id)
        OR (sqlc.narg(tenant_id) IS NULL AND action IN ('tenant.created', 'tenant.renamed')))
    AND (sqlc.narg(before)::uuid IS NULL OR id < sqlc.narg(before)::uuid)
ORDER BY id DESC
LIMIT @page_size;

-- name: GetTenantByKey :one
SELECT * FROM platform.tenants WHERE key = $1;

-- name: SetTenantLimits :one
UPDATE platform.tenants SET max_content_types = @max_content_types, max_fields = @max_fields,
    max_block_types = @max_block_types
WHERE id = @id RETURNING *;

-- name: LockTenantSchema :one
-- Stops the deletion of the tenant and other changes of its row until the end of
-- the transaction. It does not stop new rows that point to the tenant.
SELECT * FROM platform.tenants WHERE id = $1 AND key = $2 FOR NO KEY UPDATE;

-- name: NextSchemaVersion :exec
UPDATE platform.tenants SET schema_version = schema_version + 1 WHERE id = $1;

-- name: GetTenantLimits :one
SELECT max_content_types, max_fields, max_block_types FROM platform.tenants WHERE id = $1;

-- name: CountTenantTables :one
SELECT count(*) FROM pg_catalog.pg_class c
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
JOIN platform.tenants t ON n.nspname = 't_' || t.key
WHERE c.relkind IN ('r', 'p');

-- The daily job. A request also removes some of these rows, but only by chance.

-- name: DeleteFinishedSessions :execrows
DELETE FROM platform.sessions WHERE expires_at <= @now OR last_used_at <= @idle_since;

-- name: DeleteFinishedInvites :execrows
DELETE FROM platform.invites WHERE expires_at <= @now;

-- name: DeleteFinishedAttempts :execrows
DELETE FROM platform.login_attempts WHERE expires_at <= @now;
