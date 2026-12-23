-- name: InsertLocale :exec
INSERT INTO locales (code, name, is_default, position) VALUES ($1, $2, $3, $4);

-- name: ListLocales :many
SELECT * FROM locales ORDER BY is_default DESC, position, code;

-- name: GetLocale :one
SELECT * FROM locales WHERE code = $1;

-- name: GetDefaultLocale :one
SELECT code FROM locales WHERE is_default;

-- name: AddLocale :one
INSERT INTO locales (code, name, position)
VALUES (@code, @name, (SELECT coalesce(max(position), -1) + 1 FROM locales))
RETURNING *;

-- name: UpdateLocale :one
UPDATE locales SET name = @name, hidden = @hidden WHERE code = @code RETURNING *;

-- name: ClearDefaultLocale :exec
UPDATE locales SET is_default = false WHERE is_default;

-- name: SetDefaultLocale :exec
UPDATE locales SET is_default = true WHERE code = $1;

-- name: DeleteLocale :exec
DELETE FROM locales WHERE code = $1;

-- name: DeleteLocaleLinks :exec
DELETE FROM links WHERE locale = $1;

-- name: DeletePublishedLinks :exec
DELETE FROM links WHERE source_id = ANY(@sources::uuid[]) AND state = 'published';

-- name: ListContentTypes :many
SELECT * FROM content_types ORDER BY label, name;

-- name: ListFields :many
SELECT * FROM fields ORDER BY type_id, position, id;

-- name: InsertContentType :exec
INSERT INTO content_types (id, kind, name, label, title_field, preview_url, public, hidden)
VALUES (@id, @kind, @name, @label, @title_field, @preview_url, @public, @hidden);

-- name: UpdateContentType :exec
UPDATE content_types SET name = @name, label = @label, title_field = @title_field, preview_url = @preview_url,
    public = @public, hidden = @hidden, revision = @revision, updated_at = now()
WHERE id = @id;

-- name: DeleteContentType :exec
DELETE FROM content_types WHERE id = $1;

-- name: InsertField :exec
INSERT INTO fields (id, type_id, name, label, help, kind, required, translated, hidden, position, settings)
VALUES (@id, @type_id, @name, @label, @help, @kind, @required, @translated, @hidden, @position, @settings);

-- name: UpdateField :exec
UPDATE fields SET name = @name, label = @label, help = @help, kind = @kind, required = @required,
    translated = @translated, hidden = @hidden, position = @position, settings = @settings
WHERE id = @id AND type_id = @type_id;

-- name: DeleteFields :exec
DELETE FROM fields WHERE type_id = @type_id AND id = ANY(@ids::uuid[]);

-- name: CountDocuments :one
SELECT count(*) FROM documents WHERE type_id = @type_id::uuid;

-- name: DeleteOrphanDocuments :execrows
-- Removes entries of deleted types that no other work has.
DELETE FROM documents WHERE id IN (
    SELECT id FROM documents WHERE type_id IS NULL LIMIT @batch FOR UPDATE SKIP LOCKED);

-- name: DeleteTypeLinks :exec
DELETE FROM links WHERE source_id IN (SELECT id FROM documents WHERE type_id = @type_id::uuid);
