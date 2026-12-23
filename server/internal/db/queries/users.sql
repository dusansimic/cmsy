-- Queries on users, links and sessions. Each one has an explicit tenant
-- condition: row-level security is the second protection, not the first.
-- A NULL tenant_id means the deployment.

-- name: InsertUser :one
INSERT INTO platform.users (tenant_id, email, name, role, status, password_hash, email_unverified)
VALUES (sqlc.narg(tenant_id), @email, @name, @role, @status, sqlc.narg(password_hash), @email_unverified)
RETURNING *;

-- name: GetUser :one
SELECT * FROM platform.users
WHERE id = @id AND tenant_id IS NOT DISTINCT FROM sqlc.narg(tenant_id);

-- name: LockUser :one
-- Other changes of the user wait until the transaction ends.
SELECT * FROM platform.users
WHERE id = @id AND tenant_id IS NOT DISTINCT FROM sqlc.narg(tenant_id)
FOR NO KEY UPDATE;

-- name: GetUserByEmail :one
SELECT * FROM platform.users
WHERE tenant_id = @tenant_id AND email = @email;

-- name: GetDeploymentAdminByEmail :one
SELECT * FROM platform.users
WHERE tenant_id IS NULL AND email = @email;

-- name: GetDeploymentAdmin :one
SELECT * FROM platform.users WHERE tenant_id IS NULL;

-- name: ListUsers :many
SELECT * FROM platform.users
WHERE tenant_id = @tenant_id
    AND (sqlc.narg(status)::text IS NULL OR status = sqlc.narg(status)::text)
ORDER BY email;

-- name: LockActiveAdmins :many
-- The order of the IDs prevents deadlocks between two admins.
SELECT id FROM platform.users
WHERE tenant_id = @tenant_id AND role = 'admin' AND status = 'active'
ORDER BY id
FOR NO KEY UPDATE;

-- name: SetUserName :one
UPDATE platform.users SET name = @name
WHERE id = @id AND tenant_id IS NOT DISTINCT FROM sqlc.narg(tenant_id)
RETURNING *;

-- name: SetUserAccess :one
UPDATE platform.users SET role = @role, status = @status
WHERE id = @id AND tenant_id = @tenant_id
RETURNING *;

-- name: SetUserPassword :exec
UPDATE platform.users SET password_hash = @password_hash
WHERE id = @id AND tenant_id IS NOT DISTINCT FROM sqlc.narg(tenant_id);

-- name: SetUserLogin :one
UPDATE platform.users SET last_login_at = @now, password_hash = @password_hash
WHERE id = @id AND tenant_id IS NOT DISTINCT FROM sqlc.narg(tenant_id)
RETURNING *;

-- name: DeleteUserWithoutLogin :one
-- Removes a user who only asked for access and never logged in. The identity
-- goes away with the user.
DELETE FROM platform.users
WHERE tenant_id = @tenant_id AND email = @email
    AND status IN ('pending', 'rejected') AND last_login_at IS NULL
RETURNING *;

-- name: DeletePendingUsers :many
-- Removes the users who wait for approval and never logged in.
DELETE FROM platform.users
WHERE tenant_id = @tenant_id AND status = 'pending' AND last_login_at IS NULL
RETURNING *;

-- name: ListTenantUserCounts :many
SELECT tenant_id,
    count(*) FILTER (WHERE status = 'active') AS active,
    count(*) FILTER (WHERE status = 'pending') AS pending
FROM platform.users
WHERE tenant_id IS NOT NULL
GROUP BY tenant_id;

-- name: ListPendingUsers :many
-- sqlc.embed does not work with a schema name, so the columns are a list.
SELECT users.id, users.email, users.name, users.role, users.status, users.password_hash,
    users.created_at, users.last_login_at, users.email_unverified, tenants.slug AS tenant_slug, tenants.name AS tenant_name
FROM platform.users
JOIN platform.tenants ON tenants.id = users.tenant_id
WHERE users.status = 'pending'
ORDER BY users.created_at, users.id;

-- name: InsertInvite :one
INSERT INTO platform.invites
    (purpose, tenant_id, email, name, role, user_id, token_hash, created_by, created_at, expires_at)
VALUES
    (@purpose, sqlc.narg(tenant_id), sqlc.narg(email), @name, sqlc.narg(role), sqlc.narg(user_id),
     @token_hash, sqlc.narg(created_by), @created_at, @expires_at)
RETURNING *;

-- name: GetInvite :one
SELECT * FROM platform.invites
WHERE token_hash = @token_hash AND purpose = @purpose
    AND tenant_id IS NOT DISTINCT FROM sqlc.narg(tenant_id) AND expires_at > @now;

-- name: UseInvite :one
-- Deletes the link, so that it works one time, also for two requests at once.
DELETE FROM platform.invites
WHERE token_hash = @token_hash AND purpose = @purpose
    AND tenant_id IS NOT DISTINCT FROM sqlc.narg(tenant_id) AND expires_at > @now
RETURNING *;

-- name: ListInvites :many
SELECT * FROM platform.invites
WHERE tenant_id = @tenant_id AND purpose = 'invite' AND expires_at > @now
ORDER BY email;

-- name: RevokeInvite :one
DELETE FROM platform.invites
WHERE id = @id AND tenant_id = @tenant_id AND purpose = 'invite'
RETURNING *;

-- name: DeleteInviteByEmail :exec
DELETE FROM platform.invites
WHERE tenant_id = @tenant_id AND email = @email AND purpose = 'invite';

-- name: DeletePasswordResets :exec
DELETE FROM platform.invites
WHERE user_id = @user_id AND purpose = 'password_reset'
    AND tenant_id IS NOT DISTINCT FROM sqlc.narg(tenant_id);

-- name: DeleteLinksMadeBy :exec
DELETE FROM platform.invites
WHERE created_by = @created_by AND tenant_id = @tenant_id;

-- name: DeleteSetupLinks :exec
DELETE FROM platform.invites WHERE purpose = 'setup';

-- name: DeleteExpiredInvites :exec
DELETE FROM platform.invites
WHERE expires_at <= @now AND tenant_id IS NOT DISTINCT FROM sqlc.narg(tenant_id);

-- name: InsertSession :one
INSERT INTO platform.sessions
    (token_hash, tenant_id, user_id, created_at, last_used_at, expires_at, user_agent, ip)
VALUES
    (@token_hash, sqlc.narg(tenant_id), @user_id, @now, @now, @expires_at, @user_agent, @ip)
RETURNING *;

-- name: GetSession :one
-- Only an active user has a session.
SELECT sessions.id AS session_id, sessions.last_used_at,
    users.id AS user_id, users.email, users.name, users.role
FROM platform.sessions
JOIN platform.users ON users.id = sessions.user_id AND users.scope = sessions.scope
WHERE sessions.token_hash = @token_hash
    AND sessions.tenant_id IS NOT DISTINCT FROM sqlc.narg(tenant_id)
    AND sessions.expires_at > @now
    AND sessions.last_used_at > @idle_since
    AND users.status = 'active';

-- name: TouchSession :exec
UPDATE platform.sessions SET last_used_at = @now
WHERE token_hash = @token_hash AND tenant_id IS NOT DISTINCT FROM sqlc.narg(tenant_id);

-- name: ListSessions :many
SELECT * FROM platform.sessions
WHERE user_id = @user_id AND tenant_id IS NOT DISTINCT FROM sqlc.narg(tenant_id)
    AND expires_at > @now AND last_used_at > @idle_since
ORDER BY last_used_at DESC, id;

-- name: DeleteSession :execrows
DELETE FROM platform.sessions
WHERE id = @id AND user_id = @user_id AND tenant_id IS NOT DISTINCT FROM sqlc.narg(tenant_id);

-- name: DeleteSessionByToken :exec
DELETE FROM platform.sessions
WHERE token_hash = @token_hash AND tenant_id IS NOT DISTINCT FROM sqlc.narg(tenant_id);

-- name: DeleteUserSessions :exec
-- Keeps the session "keep". The nil UUID keeps none.
DELETE FROM platform.sessions
WHERE user_id = @user_id AND tenant_id IS NOT DISTINCT FROM sqlc.narg(tenant_id) AND id <> @keep;

-- name: DeleteOldSessions :exec
-- Keeps the newest sessions of the user.
DELETE FROM platform.sessions
WHERE id IN (
    SELECT old.id FROM platform.sessions AS old
    WHERE old.user_id = @user_id AND old.tenant_id IS NOT DISTINCT FROM sqlc.narg(tenant_id)
    ORDER BY old.created_at DESC, old.id DESC
    OFFSET sqlc.arg(keep)::int
);

-- name: DeleteExpiredSessions :exec
DELETE FROM platform.sessions
WHERE (expires_at <= @now OR last_used_at <= @idle_since)
    AND tenant_id IS NOT DISTINCT FROM sqlc.narg(tenant_id);

-- name: SetUserEmail :exec
UPDATE platform.users SET email = @email, email_unverified = false
WHERE id = @id AND tenant_id = @tenant_id;

-- name: CountPendingUsers :one
SELECT count(*) FROM platform.users WHERE tenant_id = @tenant_id AND status = 'pending';

-- name: ListUserNames :many
SELECT id, name FROM platform.users
WHERE tenant_id = @tenant_id::uuid AND id = ANY(@ids::uuid[]);
