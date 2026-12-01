-- +goose Up
CREATE TABLE attachments (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    owner_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    object_key TEXT NOT NULL,
    content_type TEXT NOT NULL,
    size_bytes BIGINT NOT NULL,
    message_id UUID REFERENCES messages(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT attachments_key_length CHECK (octet_length(object_key) <= 1024),
    CONSTRAINT attachments_size_positive CHECK (size_bytes > 0)
);
CREATE UNIQUE INDEX idx_attachments_object_key ON attachments(object_key);
CREATE INDEX idx_attachments_message ON attachments(message_id) WHERE message_id IS NOT NULL;
CREATE INDEX idx_attachments_owner ON attachments(owner_id);
CREATE INDEX idx_attachments_unattached ON attachments(created_at) WHERE message_id IS NULL;

-- +goose Down
DROP TABLE attachments;
