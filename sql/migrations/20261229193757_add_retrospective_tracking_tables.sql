-- +goose Up
CREATE TABLE voice_room_sessions (
    livekit_room_sid   TEXT PRIMARY KEY,
    server_id          UUID NULL,
    room_id            UUID NULL REFERENCES rooms(id) ON DELETE SET NULL,
    dm_conversation_id UUID NULL,
    started_at         TIMESTAMPTZ NOT NULL,
    ended_at           TIMESTAMPTZ NULL,
    duration_seconds   INTEGER NULL CHECK (duration_seconds IS NULL OR duration_seconds >= 0),
    peak_participants  INTEGER NOT NULL DEFAULT 0 CHECK (peak_participants >= 0),
    close_reason       TEXT NULL CHECK (close_reason IN ('room_finished', 'room_gone', 'sweep', 'shutdown')),
    CHECK (num_nonnulls(room_id, dm_conversation_id) <= 1)
);
CREATE INDEX idx_voice_room_sessions_started ON voice_room_sessions(started_at);

CREATE TABLE voice_participation_sessions (
    id                      UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    livekit_participant_sid TEXT UNIQUE NOT NULL,
    livekit_room_sid        TEXT NULL REFERENCES voice_room_sessions(livekit_room_sid) ON DELETE SET NULL,
    server_id               UUID NULL,
    room_id                 UUID NULL REFERENCES rooms(id) ON DELETE SET NULL,
    dm_conversation_id      UUID NULL,
    user_id                 UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    joined_at               TIMESTAMPTZ NOT NULL,
    left_at                 TIMESTAMPTZ NULL,
    duration_seconds        INTEGER NULL CHECK (duration_seconds IS NULL OR duration_seconds >= 0),
    away_seconds            INTEGER NOT NULL DEFAULT 0 CHECK (away_seconds >= 0),
    screen_share_seconds    INTEGER NOT NULL DEFAULT 0 CHECK (screen_share_seconds >= 0),
    camera_seconds          INTEGER NOT NULL DEFAULT 0 CHECK (camera_seconds >= 0),
    muted_seconds           INTEGER NOT NULL DEFAULT 0 CHECK (muted_seconds >= 0),
    client_platform         TEXT NOT NULL DEFAULT 'unknown' CHECK (client_platform IN ('web', 'pwa', 'desktop', 'unknown')),
    open_source             TEXT NOT NULL CHECK (open_source IN ('webhook', 'hydrate')),
    close_source            TEXT NULL CHECK (close_source IN ('webhook', 'room_finished', 'room_gone', 'hydrate', 'sweep')),
    CHECK (num_nonnulls(room_id, dm_conversation_id) <= 1)
);
CREATE INDEX idx_vps_user_joined ON voice_participation_sessions(user_id, joined_at);
CREATE INDEX idx_vps_open ON voice_participation_sessions(joined_at) WHERE left_at IS NULL;
CREATE INDEX idx_vps_room_window ON voice_participation_sessions(room_id, joined_at, left_at);
CREATE INDEX idx_vps_room_sid_open ON voice_participation_sessions(livekit_room_sid) WHERE left_at IS NULL;

CREATE TABLE voice_copresence_daily (
    day_utc         DATE NOT NULL,
    user_a_id       UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    user_b_id       UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    overlap_seconds INTEGER NOT NULL CHECK (overlap_seconds >= 0),
    PRIMARY KEY (day_utc, user_a_id, user_b_id),
    CHECK (user_a_id < user_b_id)
);

CREATE TABLE activity_daily (
    day_utc   DATE NOT NULL,
    user_id   UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    server_id UUID NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
    room_id   UUID NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
    metric    TEXT NOT NULL CHECK (metric IN (
        'screen_share_started',
        'screen_share_seconds',
        'camera_started',
        'camera_seconds',
        'away_entered',
        'away_seconds',
        'image_uploaded_count',
        'image_uploaded_bytes',
        'gif_sent',
        'custom_emoji_used',
        'sticker_used',
        'mention_sent',
        'pin_created',
        'app_opened_web',
        'app_opened_pwa'
    )),
    value     BIGINT NOT NULL CHECK (value >= 0),
    PRIMARY KEY (day_utc, user_id, server_id, room_id, metric)
);

ALTER TABLE users
    ADD COLUMN timezone TEXT NOT NULL DEFAULT 'UTC';

-- +goose Down
ALTER TABLE users
    DROP COLUMN IF EXISTS timezone;

DROP TABLE IF EXISTS activity_daily;
DROP TABLE IF EXISTS voice_copresence_daily;
DROP TABLE IF EXISTS voice_participation_sessions;
DROP TABLE IF EXISTS voice_room_sessions;
