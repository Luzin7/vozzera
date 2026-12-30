-- name: UserExists :one
SELECT EXISTS (SELECT 1 FROM users WHERE id = $1);

-- name: GetOrCreateConversation :one
INSERT INTO dm_conversations (user_a_id, user_b_id)
VALUES (sqlc.arg(user_a_id)::uuid, sqlc.arg(user_b_id)::uuid)
ON CONFLICT (user_a_id, user_b_id) DO UPDATE
SET user_a_id = EXCLUDED.user_a_id
RETURNING id, user_a_id, user_b_id, last_message_at, created_at;

-- name: GetConversationForParticipant :one
SELECT id, user_a_id, user_b_id, last_message_at, created_at
FROM dm_conversations
WHERE id = sqlc.arg(id)::uuid
    AND (user_a_id = sqlc.arg(user_id)::uuid OR user_b_id = sqlc.arg(user_id)::uuid);

-- name: GetConversationSummaryForUser :one
SELECT
    c.id,
    c.user_a_id,
    c.user_b_id,
    c.last_message_at,
    c.created_at,
    peer.id AS peer_user_id,
    peer.username AS peer_username,
    peer.display_name AS peer_display_name,
    peer.avatar_key AS peer_avatar_key,
    peer.avatar_version AS peer_avatar_version,
    (lm.id IS NOT NULL)::boolean AS has_last_message,
    COALESCE(lm.id, '00000000-0000-0000-0000-000000000000'::uuid)::uuid AS last_message_id,
    COALESCE(lm.user_id, '00000000-0000-0000-0000-000000000000'::uuid)::uuid AS last_message_user_id,
    COALESCE(lm.content, '')::text AS last_message_content,
    COALESCE(lm.created_at, 'epoch'::timestamptz)::timestamptz AS last_message_created_at
FROM dm_conversations c
JOIN users peer ON peer.id = CASE WHEN c.user_a_id = sqlc.arg(user_id)::uuid THEN c.user_b_id ELSE c.user_a_id END
LEFT JOIN LATERAL (
    SELECT m.id, m.user_id, m.content, m.created_at
    FROM dm_messages m
    WHERE m.dm_conversation_id = c.id AND m.deleted_at IS NULL
    ORDER BY m.created_at DESC, m.id DESC
    LIMIT 1
) lm ON true
WHERE c.id = sqlc.arg(id)::uuid
    AND (c.user_a_id = sqlc.arg(user_id)::uuid OR c.user_b_id = sqlc.arg(user_id)::uuid);

-- name: ListConversationsForUser :many
SELECT
    c.id,
    c.user_a_id,
    c.user_b_id,
    c.last_message_at,
    c.created_at,
    peer.id AS peer_user_id,
    peer.username AS peer_username,
    peer.display_name AS peer_display_name,
    peer.avatar_key AS peer_avatar_key,
    peer.avatar_version AS peer_avatar_version,
    (lm.id IS NOT NULL)::boolean AS has_last_message,
    COALESCE(lm.id, '00000000-0000-0000-0000-000000000000'::uuid)::uuid AS last_message_id,
    COALESCE(lm.user_id, '00000000-0000-0000-0000-000000000000'::uuid)::uuid AS last_message_user_id,
    COALESCE(lm.content, '')::text AS last_message_content,
    COALESCE(lm.created_at, 'epoch'::timestamptz)::timestamptz AS last_message_created_at
FROM dm_conversations c
JOIN users peer ON peer.id = CASE WHEN c.user_a_id = sqlc.arg(user_id)::uuid THEN c.user_b_id ELSE c.user_a_id END
LEFT JOIN LATERAL (
    SELECT m.id, m.user_id, m.content, m.created_at
    FROM dm_messages m
    WHERE m.dm_conversation_id = c.id AND m.deleted_at IS NULL
    ORDER BY m.created_at DESC, m.id DESC
    LIMIT 1
) lm ON true
WHERE c.user_a_id = sqlc.arg(user_id)::uuid OR c.user_b_id = sqlc.arg(user_id)::uuid
ORDER BY COALESCE(c.last_message_at, c.created_at) DESC, c.id DESC;

-- name: CreateDMMessage :one
INSERT INTO dm_messages (dm_conversation_id, user_id, content, reply_to_message_id, reply_to_username, reply_to_content)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING id, dm_conversation_id, user_id, content, created_at;

-- name: TouchConversationLastMessage :exec
UPDATE dm_conversations
SET last_message_at = GREATEST(COALESCE(last_message_at, sqlc.arg(at)::timestamptz), sqlc.arg(at)::timestamptz)
WHERE id = sqlc.arg(id)::uuid;

-- name: GetDMReplyTarget :one
SELECT
    m.id,
    m.content,
    u.username
FROM dm_messages m
JOIN users u ON m.user_id = u.id
WHERE m.id = $1 AND m.dm_conversation_id = $2 AND m.deleted_at IS NULL;

-- name: GetDMMessages :many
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
FROM dm_messages m
JOIN users u ON m.user_id = u.id
WHERE m.dm_conversation_id = $1 AND m.deleted_at IS NULL
ORDER BY m.created_at DESC, m.id DESC
LIMIT $2;

-- name: GetDMMessagesBefore :many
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
FROM dm_messages m
JOIN users u ON m.user_id = u.id
WHERE m.dm_conversation_id = $1
    AND m.deleted_at IS NULL
    AND (m.created_at, m.id) < (sqlc.arg(before_created_at)::timestamptz, sqlc.arg(before_id)::uuid)
ORDER BY m.created_at DESC, m.id DESC
LIMIT $2;

-- name: UpdateDMMessage :one
UPDATE dm_messages
SET content = $1, updated_at = NOW()
WHERE id = $2 AND user_id = $3 AND dm_conversation_id = $4 AND deleted_at IS NULL
RETURNING id, dm_conversation_id, content, updated_at;

-- name: DeleteDMMessage :one
UPDATE dm_messages
SET deleted_at = NOW(), content = ''
WHERE id = $1 AND dm_conversation_id = $2 AND user_id = $3 AND deleted_at IS NULL
RETURNING id, dm_conversation_id, user_id, content, created_at;

-- name: LockDMMessage :one
SELECT id FROM dm_messages
WHERE id = sqlc.arg(message_id)::uuid AND dm_conversation_id = sqlc.arg(conversation_id)::uuid
FOR UPDATE;

-- name: GetDMReactionState :one
SELECT
    (SELECT COUNT(DISTINCT emoji) FROM dm_message_reactions WHERE message_id = m.id)::int AS distinct_emoji_count,
    EXISTS (
        SELECT 1 FROM dm_message_reactions mr
        WHERE mr.message_id = m.id AND mr.emoji = sqlc.arg(reaction_emoji)
    ) AS emoji_exists
FROM dm_messages m
WHERE m.id = sqlc.arg(message_id)::uuid
    AND m.dm_conversation_id = sqlc.arg(conversation_id)::uuid
    AND m.deleted_at IS NULL;

-- name: AddDMReaction :execrows
INSERT INTO dm_message_reactions (message_id, user_id, emoji)
VALUES (sqlc.arg(message_id)::uuid, sqlc.arg(user_id)::uuid, sqlc.arg(emoji))
ON CONFLICT DO NOTHING;

-- name: RemoveDMReaction :execrows
DELETE FROM dm_message_reactions
WHERE message_id = sqlc.arg(message_id)::uuid
    AND user_id = sqlc.arg(user_id)::uuid
    AND emoji = sqlc.arg(emoji);

-- name: GetDMReactionsByMessageIDs :many
SELECT
    r.message_id,
    r.emoji,
    COUNT(*)::int AS count,
    array_agg(r.user_id ORDER BY r.created_at, r.user_id)::uuid[] AS user_ids
FROM dm_message_reactions r
WHERE r.message_id = ANY(sqlc.slice('message_ids')::uuid[])
GROUP BY r.message_id, r.emoji
ORDER BY r.message_id, MIN(r.created_at), r.emoji;

-- name: ClaimDMAttachment :one
UPDATE attachments SET dm_message_id = $1
WHERE id = $2 AND owner_id = $3 AND message_id IS NULL AND dm_message_id IS NULL
RETURNING id, object_key, content_type, size_bytes;

-- name: GetDMMessageAttachments :many
SELECT id, dm_message_id, object_key, content_type, size_bytes
FROM attachments
WHERE dm_message_id = ANY($1::uuid[])
ORDER BY created_at, id;

-- name: GetDMAuthorProfile :one
SELECT display_name, avatar_key, avatar_version FROM users WHERE id = $1;
