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

-- name: DeleteLocaleAssetTexts :exec
DELETE FROM asset_texts WHERE locale = $1;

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

-- name: InsertDocument :execrows
-- No row means that the ID is used. A transaction that inserts it now is waited for.
INSERT INTO documents (id, type_id, created_by, updated_by)
VALUES (@id, @type_id::uuid, @user_id::uuid, @user_id::uuid)
ON CONFLICT (id) DO NOTHING;

-- name: ReadDocument :one
-- A change of the entry waits, so that all reads of one transaction agree.
SELECT * FROM documents WHERE id = $1 FOR SHARE;

-- name: LockDocument :one
-- Other changes of the entry wait. Links to the entry do not.
SELECT * FROM documents WHERE id = $1 FOR NO KEY UPDATE;

-- name: LockDocumentForDeletion :one
-- New links to the entry wait too.
SELECT * FROM documents WHERE id = $1 FOR UPDATE;

-- name: LockTargets :many
-- The targets of new links. They cannot be deleted until the transaction ends.
SELECT id, type_id FROM documents WHERE id = ANY(@ids::uuid[]) ORDER BY id FOR KEY SHARE;

-- name: LockSingleType :exec
-- One transaction at a time can make the entry of a single type.
SELECT pg_advisory_xact_lock(hashtextextended('cmsy.single:' || @type_id::text, 0));

-- name: FirstEntry :one
SELECT id FROM documents WHERE type_id = @type_id::uuid ORDER BY id LIMIT 1;

-- name: SaveDocument :exec
UPDATE documents SET revision = @revision, status = @status, ready_revision = sqlc.narg(ready_revision),
    updated_by = @user_id::uuid, updated_at = now()
WHERE id = @id;

-- name: MarkPublished :exec
UPDATE documents SET status = @status, published_at = now(),
    first_published_at = coalesce(first_published_at, now()),
    ready_revision = NULL, ready_by = NULL, ready_at = NULL,
    review_note = NULL, review_note_by = NULL, review_note_at = NULL
WHERE id = @id;

-- name: MarkUnpublished :exec
UPDATE documents SET status = @status::text,
    published_at = CASE WHEN @status::text = 'draft' THEN NULL ELSE published_at END
WHERE id = @id;

-- name: MarkDrafts :exec
-- For entries that lost their published rows.
UPDATE documents SET status = 'draft', published_at = NULL WHERE id = ANY(@ids::uuid[]);

-- name: MarkReady :exec
UPDATE documents SET ready_revision = revision, ready_by = @user_id::uuid, ready_at = now(),
    review_note = NULL, review_note_by = NULL, review_note_at = NULL
WHERE id = @id;

-- name: RemoveReady :exec
UPDATE documents SET ready_revision = NULL, ready_by = NULL, ready_at = NULL WHERE id = @id;

-- name: SendBack :exec
UPDATE documents SET ready_revision = NULL,
    review_note = @note::text, review_note_by = @user_id::uuid, review_note_at = now()
WHERE id = @id;

-- name: DeleteEntryLinks :exec
DELETE FROM links WHERE source_id = $1;

-- name: DeleteDocument :exec
DELETE FROM documents WHERE id = $1;

-- name: ListReady :many
-- The oldest mark first.
SELECT * FROM documents
WHERE ready_revision = revision AND type_id = ANY(@types::uuid[])
    AND (ready_at, id) > (@after_at::timestamptz, @after_id::uuid)
ORDER BY ready_at, id
LIMIT @page;

-- name: ListSentBack :many
-- The newest note first.
SELECT * FROM documents
WHERE review_note IS NOT NULL AND ready_by = @user_id::uuid AND type_id = ANY(@types::uuid[])
    AND (review_note_at, id) < (@before_at::timestamptz, @before_id::uuid)
ORDER BY review_note_at DESC, id DESC
LIMIT @page;

-- name: CountReady :one
SELECT count(*) FROM documents WHERE ready_revision = revision AND type_id = ANY(@types::uuid[]);

-- name: CountSentBack :one
SELECT count(*) FROM documents
WHERE review_note IS NOT NULL AND ready_by = @user_id::uuid AND type_id = ANY(@types::uuid[]);
