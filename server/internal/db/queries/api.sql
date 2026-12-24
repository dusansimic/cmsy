-- The tokens of the content API.

-- name: LockAPITokens :exec
-- One transaction at a time adds a token to a tenant, so that the limit holds.
SELECT pg_advisory_xact_lock(hashtextextended('cmsy.api_tokens:' || @tenant_key::text, 0));

-- name: CountAPITokens :one
SELECT count(*) FROM platform.api_tokens WHERE tenant_id = @tenant_id;

-- name: InsertAPIToken :one
INSERT INTO platform.api_tokens (tenant_id, name, kind, token_hash, hint, created_by, expires_at)
VALUES (@tenant_id, @name, @kind, @token_hash, @hint, sqlc.narg(created_by), sqlc.narg(expires_at))
RETURNING *;

-- name: ListAPITokens :many
-- Newest first. The name of the creator is empty if the user does not exist
-- any more.
SELECT t.*, coalesce(u.name, '') AS created_by_name
FROM platform.api_tokens t
LEFT JOIN platform.users u ON u.id = t.created_by
WHERE t.tenant_id = @tenant_id
ORDER BY t.id DESC;

-- name: DeleteAPIToken :one
DELETE FROM platform.api_tokens WHERE tenant_id = @tenant_id AND id = @id RETURNING name, kind;

-- name: FindAPIToken :one
SELECT id, kind, expires_at, last_used_at FROM platform.api_tokens
WHERE tenant_id = @tenant_id AND token_hash = @token_hash;

-- name: TouchAPIToken :exec
-- At most one write in the interval, also with many requests at once.
UPDATE platform.api_tokens SET last_used_at = @now::timestamptz
WHERE tenant_id = @tenant_id AND id = @id
    AND (last_used_at IS NULL OR last_used_at <= @before::timestamptz);
