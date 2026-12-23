-- The media library.

-- name: InsertAsset :exec
INSERT INTO assets (id, kind, created_by) VALUES (@id, @kind, @user_id::uuid);

-- name: InsertAssetVersion :exec
INSERT INTO asset_versions
    (asset_id, version, file_id, file_name, mime_type, size, width, height, resizable, placeholder, uploaded_by)
VALUES
    (@asset_id, @version, @file_id, @file_name, @mime_type, @size, @width, @height, @resizable, @placeholder,
     @user_id::uuid);

-- name: ReadAssets :many
-- The assets with their newest version.
SELECT a.id, a.version, a.revision, a.kind, a.focus_x, a.focus_y, a.created_by, a.created_at,
    v.file_id, v.file_name, v.mime_type, v.size, v.width, v.height, v.resizable, v.placeholder
FROM assets a
JOIN asset_versions v ON v.asset_id = a.id AND v.version = a.version
WHERE a.id = ANY(@ids::uuid[]);

-- name: GetAssetKind :one
SELECT kind FROM assets WHERE id = $1;

-- name: ListAssetKinds :many
SELECT id, kind FROM assets WHERE id = ANY(@ids::uuid[]);

-- name: AssetExists :one
SELECT EXISTS (SELECT FROM assets WHERE id = $1);

-- name: LockAsset :one
-- Other changes of the asset wait, and also new uses of it.
SELECT * FROM assets WHERE id = $1 FOR UPDATE;

-- name: LockLinkedAssets :many
-- The assets of new links. They cannot be deleted until the transaction ends.
SELECT id FROM assets WHERE id = ANY(@ids::uuid[]) ORDER BY id FOR KEY SHARE;

-- name: GetAssetFile :one
-- One version, for the public address of the file.
SELECT file_id, file_name, mime_type, resizable, width, height FROM asset_versions
WHERE asset_id = @asset_id AND version = @version;

-- name: NextAssetVersion :one
UPDATE assets SET version = version + 1, revision = revision + 1, updated_at = now()
WHERE id = $1
RETURNING version;

-- name: UpdateAsset :exec
UPDATE assets SET focus_x = @focus_x, focus_y = @focus_y, revision = revision + 1, updated_at = now()
WHERE id = @id;

-- name: SetAssetFileName :exec
UPDATE asset_versions SET file_name = @file_name WHERE asset_id = @asset_id AND version = @version;

-- name: ListAssetTexts :many
SELECT * FROM asset_texts
WHERE asset_id = ANY(@ids::uuid[]) AND locale = ANY(@locales::text[])
ORDER BY asset_id, array_position(@locales::text[], locale);

-- name: SetAssetText :exec
INSERT INTO asset_texts (asset_id, locale, text) VALUES (@asset_id, @locale, @text)
ON CONFLICT (asset_id, locale) DO UPDATE SET text = excluded.text;

-- name: DeleteAssetText :exec
DELETE FROM asset_texts WHERE asset_id = @asset_id AND locale = @locale;

-- name: DeleteAsset :exec
DELETE FROM assets WHERE id = $1;

-- name: InsertPendingUpload :exec
INSERT INTO pending_uploads (file_id, asset_id) VALUES (@file_id, @asset_id);

-- name: DeletePendingUpload :execrows
DELETE FROM pending_uploads WHERE file_id = $1;

-- name: ListAbandonedUploads :many
SELECT file_id FROM pending_uploads WHERE started_at < @before ORDER BY started_at;

-- name: LockAbandonedUpload :one
-- The upload of the row cannot commit until the transaction ends.
SELECT asset_id FROM pending_uploads WHERE file_id = @file_id AND started_at < @before FOR UPDATE;

-- name: FileHasVersion :one
SELECT EXISTS (SELECT FROM asset_versions WHERE file_id = $1);
