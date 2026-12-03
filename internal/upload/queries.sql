-- name: LockOwner :one
SELECT id FROM users WHERE id = $1 FOR UPDATE;

-- name: OwnerBytes :one
SELECT COALESCE(SUM(size_bytes), 0)::bigint FROM attachments WHERE owner_id = $1;

-- name: CreateAttachment :one
INSERT INTO attachments (id, owner_id, object_key, content_type, size_bytes)
VALUES ($1, $2, $3, $4, $5) RETURNING *;

-- name: GetAttachment :one
SELECT * FROM attachments WHERE id = $1;

-- name: DeleteUnattached :one
DELETE FROM attachments WHERE id = $1 AND owner_id = $2 AND message_id IS NULL RETURNING object_key;

-- name: GetMessageAttachment :one
SELECT a.*, m.room_id FROM attachments a JOIN messages m ON m.id = a.message_id
WHERE a.id = $1 AND m.deleted_at IS NULL;

-- name: LockUnattached :one
SELECT * FROM attachments WHERE id = $1 AND owner_id = $2 AND message_id IS NULL FOR UPDATE;

-- name: LockExpired :one
SELECT a.* FROM attachments a
WHERE a.created_at < now() - interval '1 hour'
AND (a.message_id IS NULL OR EXISTS (SELECT 1 FROM messages m WHERE m.id = a.message_id AND m.deleted_at IS NOT NULL))
ORDER BY a.created_at LIMIT 1 FOR UPDATE OF a SKIP LOCKED;

-- name: DeleteAttachmentByID :exec
DELETE FROM attachments WHERE id = $1;

-- name: AttachmentKeyExists :one
SELECT EXISTS (SELECT 1 FROM attachments WHERE object_key = $1);

-- name: MessageAttachments :many
SELECT * FROM attachments WHERE message_id = $1;

-- name: OldAttachmentKeys :many
SELECT id, object_key FROM attachments WHERE created_at < now() - interval '24 hours' AND object_key LIKE 'u/%';
