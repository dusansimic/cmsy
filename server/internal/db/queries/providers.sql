-- Queries on login providers, identities and login attempts. As in users.sql,
-- each one has an explicit tenant condition.

-- name: LockProvider :exec
-- One change of the provider or its identities for a tenant at a time, until
-- the transaction ends. It needs no right on a table.
SELECT pg_advisory_xact_lock(hashtextextended('cmsy-idp-' || sqlc.arg(tenant_id)::uuid::text, 0));

-- name: GetProvider :one
SELECT * FROM platform.idps WHERE tenant_id = @tenant_id;

-- name: ListProviderSecrets :many
-- Of all tenants, for the check of the secret key at start.
SELECT tenant_id, client_secret FROM platform.idps;

-- name: SaveProvider :one
INSERT INTO platform.idps
    (tenant_id, preset, address, application, issuer, client_id, client_secret,
     button_label, trust_emails, allowed_domains, enabled, updated_at)
VALUES
    (@tenant_id, @preset, @address, @application, @issuer, @client_id, @client_secret,
     @button_label, @trust_emails, @allowed_domains, @enabled, @updated_at)
ON CONFLICT (tenant_id) DO UPDATE SET
    preset = EXCLUDED.preset,
    address = EXCLUDED.address,
    application = EXCLUDED.application,
    issuer = EXCLUDED.issuer,
    client_id = EXCLUDED.client_id,
    client_secret = EXCLUDED.client_secret,
    button_label = EXCLUDED.button_label,
    trust_emails = EXCLUDED.trust_emails,
    allowed_domains = EXCLUDED.allowed_domains,
    enabled = EXCLUDED.enabled,
    updated_at = EXCLUDED.updated_at
RETURNING *;

-- name: DeleteProvider :execrows
DELETE FROM platform.idps WHERE tenant_id = @tenant_id;

-- name: GetIdentity :one
SELECT * FROM platform.user_identities
WHERE idp_id = @idp_id AND subject = @subject AND tenant_id = @tenant_id;

-- name: HasIdentity :one
SELECT EXISTS (
    SELECT FROM platform.user_identities WHERE user_id = @user_id AND tenant_id = @tenant_id
);

-- name: InsertIdentity :exec
INSERT INTO platform.user_identities (idp_id, subject, tenant_id, user_id)
VALUES (@idp_id, @subject, @tenant_id, @user_id);

-- name: DeleteIdentity :execrows
DELETE FROM platform.user_identities WHERE user_id = @user_id AND tenant_id = @tenant_id;

-- name: DeleteIdentities :execrows
DELETE FROM platform.user_identities WHERE tenant_id = @tenant_id;

-- name: InsertLoginAttempt :exec
INSERT INTO platform.login_attempts
    (state_hash, browser_hash, tenant_id, idp_id, purpose, nonce, pkce_verifier,
     user_id, test_id, test_result, created_at, expires_at)
VALUES
    (@state_hash, @browser_hash, @tenant_id, @idp_id, @purpose, @nonce, @pkce_verifier,
     sqlc.narg(user_id), sqlc.narg(test_id), sqlc.narg(test_result), @created_at, @expires_at);

-- name: TakeLoginAttempt :one
-- Deletes the attempt, so that it works one time, also for two requests at once.
DELETE FROM platform.login_attempts
WHERE state_hash = @state_hash AND browser_hash = @browser_hash AND tenant_id = @tenant_id
    AND expires_at > @now AND purpose <> 'test'
RETURNING *;

-- name: TakeTestAttempt :one
-- A test stays for its result. The result marks it as used.
UPDATE platform.login_attempts SET test_result = @test_result
WHERE state_hash = @state_hash AND browser_hash = @browser_hash AND tenant_id = @tenant_id
    AND expires_at > @now AND purpose = 'test' AND test_result IS NULL
RETURNING *;

-- name: SetTestResult :exec
UPDATE platform.login_attempts SET test_result = @test_result
WHERE state_hash = @state_hash AND tenant_id = @tenant_id;

-- name: GetTestAttempt :one
SELECT attempts.tenant_id, attempts.test_result, tenants.slug AS tenant_slug
FROM platform.login_attempts AS attempts
JOIN platform.tenants ON tenants.id = attempts.tenant_id
WHERE attempts.test_id = @test_id AND attempts.expires_at > @now;

-- name: DeleteExpiredAttempts :exec
DELETE FROM platform.login_attempts
WHERE tenant_id = @tenant_id AND expires_at <= @now;

-- name: DeleteAttempts :exec
DELETE FROM platform.login_attempts WHERE tenant_id = @tenant_id;
