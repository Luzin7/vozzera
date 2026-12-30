-- +goose Up
CREATE TABLE dm_conversations (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_a_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    user_b_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    last_message_at TIMESTAMPTZ NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (user_a_id < user_b_id),
    UNIQUE (user_a_id, user_b_id)
);

CREATE INDEX idx_dm_conversations_user_a_id ON dm_conversations(user_a_id);
CREATE INDEX idx_dm_conversations_user_b_id ON dm_conversations(user_b_id);

CREATE TABLE dm_messages (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    dm_conversation_id UUID NOT NULL REFERENCES dm_conversations(id) ON DELETE CASCADE,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    content TEXT NOT NULL,
    reply_to_message_id UUID NULL REFERENCES dm_messages(id) ON DELETE SET NULL,
    reply_to_username TEXT NULL,
    reply_to_content TEXT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NULL,
    deleted_at TIMESTAMPTZ NULL
);

CREATE INDEX idx_dm_messages_conversation_created_id ON dm_messages(dm_conversation_id, created_at DESC, id DESC);

CREATE TABLE dm_message_reactions (
    message_id UUID NOT NULL REFERENCES dm_messages(id) ON DELETE CASCADE,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    emoji TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (message_id, user_id, emoji)
);

ALTER TABLE attachments
    ADD COLUMN dm_message_id UUID NULL REFERENCES dm_messages(id) ON DELETE SET NULL;

ALTER TABLE attachments
    ADD CONSTRAINT attachments_single_parent CHECK (num_nonnulls(message_id, dm_message_id) <= 1);

CREATE INDEX idx_attachments_dm_message ON attachments(dm_message_id) WHERE dm_message_id IS NOT NULL;
DROP INDEX IF EXISTS idx_attachments_unattached;
CREATE INDEX idx_attachments_unattached ON attachments(created_at) WHERE message_id IS NULL AND dm_message_id IS NULL;

-- +goose Down
DROP INDEX IF EXISTS idx_attachments_unattached;
CREATE INDEX idx_attachments_unattached ON attachments(created_at) WHERE message_id IS NULL;
DROP INDEX IF EXISTS idx_attachments_dm_message;
ALTER TABLE attachments DROP CONSTRAINT IF EXISTS attachments_single_parent;
ALTER TABLE attachments DROP COLUMN IF EXISTS dm_message_id;
DROP TABLE IF EXISTS dm_message_reactions;
DROP TABLE IF EXISTS dm_messages;
DROP TABLE IF EXISTS dm_conversations;
