-- +goose Up
ALTER TABLE users
    ADD COLUMN display_name TEXT NOT NULL DEFAULT '',
    ADD COLUMN bio TEXT NOT NULL DEFAULT '',
    ADD COLUMN status_text TEXT NOT NULL DEFAULT '',
    ADD COLUMN avatar_key TEXT NOT NULL DEFAULT '',
    ADD COLUMN avatar_version INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE users
    DROP COLUMN avatar_version,
    DROP COLUMN avatar_key,
    DROP COLUMN status_text,
    DROP COLUMN bio,
    DROP COLUMN display_name;
