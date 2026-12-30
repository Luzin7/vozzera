-- name: CreateMessage :one
INSERT INTO messages (room_id, user_id, content, reply_to_message_id, reply_to_username, reply_to_content)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING id, room_id, user_id, content, created_at;

-- name: GetReplyTarget :one
SELECT
    m.id,
    m.content,
    u.username
FROM messages m
JOIN users u ON m.user_id = u.id
WHERE m.id = $1 AND m.room_id = $2 AND m.deleted_at IS NULL;

-- name: GetMessagesByRoom :many
SELECT
    m.id,
    m.content,
    m.created_at,
    u.id AS user_id,
    u.username,
    u.display_name,
    u.avatar_key,
    u.avatar_version,
    m.reply_to_message_id AS reply_to_id,
    m.reply_to_username,
    m.reply_to_content
FROM messages m
JOIN users u ON m.user_id = u.id
WHERE m.room_id = $1 AND m.deleted_at IS NULL
ORDER BY m.created_at DESC, m.id DESC
LIMIT $2;

-- name: GetMessagesByRoomBefore :many
SELECT
    m.id,
    m.content,
    m.created_at,
    u.id AS user_id,
    u.username,
    u.display_name,
    u.avatar_key,
    u.avatar_version,
    m.reply_to_message_id AS reply_to_id,
    m.reply_to_username,
    m.reply_to_content
FROM messages m
JOIN users u ON m.user_id = u.id
WHERE m.room_id = $1
    AND m.deleted_at IS NULL
    AND (m.created_at, m.id) < (sqlc.arg(before_created_at)::timestamptz, sqlc.arg(before_id)::uuid)
ORDER BY m.created_at DESC, m.id DESC
LIMIT $2;

-- name: UpdateMessage :one
UPDATE messages
SET content = $1, updated_at = NOW()
WHERE id = $2 AND user_id = $3 AND room_id = $4 AND deleted_at IS NULL
RETURNING id, room_id, content, updated_at;

-- name: DeleteMessage :one
UPDATE messages
SET deleted_at = NOW(), content = NULL
WHERE id = $1 AND room_id = sqlc.arg(room_id) AND (user_id = $2 OR sqlc.arg(is_mod)::boolean)
RETURNING id, room_id, user_id, content, created_at;

-- name: LockMessage :one
SELECT id FROM messages WHERE id = sqlc.arg(message_id) FOR UPDATE;

-- name: GetReactionState :one
SELECT
    (SELECT COUNT(DISTINCT emoji) FROM message_reactions WHERE message_id = m.id)::int AS distinct_emoji_count,
    EXISTS (
        SELECT 1 FROM message_reactions mr
        WHERE mr.message_id = m.id AND mr.emoji = sqlc.arg(reaction_emoji)
    ) AS emoji_exists
FROM messages m
WHERE m.id = sqlc.arg(message_id)
    AND m.room_id = sqlc.arg(room_id)
    AND m.deleted_at IS NULL;

-- name: AddReaction :execrows
INSERT INTO message_reactions (message_id, user_id, emoji)
VALUES (sqlc.arg(message_id), sqlc.arg(user_id), sqlc.arg(emoji))
ON CONFLICT DO NOTHING;

-- name: RemoveReaction :execrows
DELETE FROM message_reactions
WHERE message_id = sqlc.arg(message_id)
    AND user_id = sqlc.arg(user_id)
    AND emoji = sqlc.arg(emoji);

-- name: GetReactionsByMessageIDs :many
SELECT
    r.message_id,
    r.emoji,
    COUNT(*)::int AS count,
    array_agg(r.user_id ORDER BY r.created_at, r.user_id)::uuid[] AS user_ids
FROM message_reactions r
WHERE r.message_id = ANY(sqlc.slice('message_ids')::uuid[])
GROUP BY r.message_id, r.emoji
ORDER BY r.message_id, MIN(r.created_at), r.emoji;

-- name: ClaimAttachment :one
UPDATE attachments SET message_id = $1
WHERE id = $2 AND owner_id = $3 AND message_id IS NULL AND dm_message_id IS NULL
RETURNING id, object_key, content_type, size_bytes;

-- name: GetMessageAttachments :many
SELECT id, message_id, object_key, content_type, size_bytes FROM attachments
WHERE message_id = ANY($1::uuid[]) ORDER BY created_at, id;

-- name: GetMessageAuthorProfile :one
SELECT display_name, avatar_key, avatar_version FROM users WHERE id = $1;
