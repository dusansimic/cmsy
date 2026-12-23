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

-- name: DeleteTenant :one
DELETE FROM platform.tenants WHERE id = $1 RETURNING key, slug, name;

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
