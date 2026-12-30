-- name: UpsertVoiceRoomSession :exec
INSERT INTO voice_room_sessions (
    livekit_room_sid,
    room_id,
    dm_conversation_id,
    started_at,
    peak_participants
)
VALUES (
    sqlc.arg(livekit_room_sid),
    sqlc.narg(room_id),
    sqlc.narg(dm_conversation_id),
    sqlc.arg(started_at),
    sqlc.arg(peak_participants)
)
ON CONFLICT (livekit_room_sid) DO UPDATE SET
    room_id = COALESCE(voice_room_sessions.room_id, EXCLUDED.room_id),
    dm_conversation_id = COALESCE(voice_room_sessions.dm_conversation_id, EXCLUDED.dm_conversation_id),
    started_at = LEAST(voice_room_sessions.started_at, EXCLUDED.started_at),
    peak_participants = GREATEST(voice_room_sessions.peak_participants, EXCLUDED.peak_participants);

-- name: InsertVoiceParticipation :exec
INSERT INTO voice_participation_sessions (
    livekit_participant_sid,
    livekit_room_sid,
    room_id,
    dm_conversation_id,
    user_id,
    joined_at,
    client_platform,
    open_source
)
VALUES (
    sqlc.arg(livekit_participant_sid),
    sqlc.arg(livekit_room_sid),
    sqlc.narg(room_id),
    sqlc.narg(dm_conversation_id),
    sqlc.arg(user_id),
    sqlc.arg(joined_at),
    sqlc.arg(client_platform),
    sqlc.arg(open_source)
)
ON CONFLICT (livekit_participant_sid) DO NOTHING;

-- name: RefreshVoiceRoomPeak :exec
UPDATE voice_room_sessions
SET peak_participants = GREATEST(
    peak_participants,
    sqlc.arg(observed_peak)::integer,
    (
        SELECT COUNT(*)::integer
        FROM voice_participation_sessions
        WHERE voice_participation_sessions.livekit_room_sid = sqlc.arg(livekit_room_sid)
          AND voice_participation_sessions.left_at IS NULL
    )
)
WHERE voice_room_sessions.livekit_room_sid = sqlc.arg(livekit_room_sid);

-- name: LockVoiceRoomSessionByParticipant :one
SELECT vrs.livekit_room_sid
FROM voice_room_sessions vrs
JOIN voice_participation_sessions vps
  ON vps.livekit_room_sid = vrs.livekit_room_sid
WHERE vps.livekit_participant_sid = sqlc.arg(livekit_participant_sid)
FOR UPDATE OF vrs;

-- name: CloseVoiceParticipation :one
UPDATE voice_participation_sessions
SET left_at = GREATEST(joined_at, sqlc.arg(left_at)::timestamptz),
    duration_seconds = GREATEST(0, EXTRACT(EPOCH FROM (sqlc.arg(left_at)::timestamptz - joined_at))::integer),
    away_seconds = away_seconds + sqlc.arg(away_seconds)::integer,
    screen_share_seconds = screen_share_seconds + sqlc.arg(screen_share_seconds)::integer,
    camera_seconds = camera_seconds + sqlc.arg(camera_seconds)::integer,
    muted_seconds = muted_seconds + sqlc.arg(muted_seconds)::integer,
    close_source = sqlc.arg(close_source)
WHERE livekit_participant_sid = sqlc.arg(livekit_participant_sid)
  AND left_at IS NULL
RETURNING id, livekit_room_sid, user_id, joined_at, left_at;

-- name: ListOpenPeerParticipations :many
SELECT user_id, MIN(joined_at)::timestamptz AS joined_at
FROM voice_participation_sessions
WHERE livekit_room_sid = sqlc.arg(livekit_room_sid)
  AND user_id <> sqlc.arg(user_id)
  AND left_at IS NULL
  AND joined_at < sqlc.arg(window_end)::timestamptz
GROUP BY user_id
ORDER BY user_id;

-- name: UpsertVoiceCopresenceDaily :exec
INSERT INTO voice_copresence_daily (day_utc, user_a_id, user_b_id, overlap_seconds)
VALUES (sqlc.arg(day_utc), sqlc.arg(user_a_id), sqlc.arg(user_b_id), sqlc.arg(overlap_seconds))
ON CONFLICT (day_utc, user_a_id, user_b_id) DO UPDATE SET
    overlap_seconds = voice_copresence_daily.overlap_seconds + EXCLUDED.overlap_seconds;

-- name: AccumulateParticipantDurations :execrows
UPDATE voice_participation_sessions
SET away_seconds = away_seconds + sqlc.arg(away_seconds)::integer,
    screen_share_seconds = screen_share_seconds + sqlc.arg(screen_share_seconds)::integer,
    camera_seconds = camera_seconds + sqlc.arg(camera_seconds)::integer
WHERE livekit_participant_sid = sqlc.arg(livekit_participant_sid)
  AND left_at IS NULL;

-- name: ListOpenParticipationSIDsByRoomSID :many
SELECT livekit_participant_sid
FROM voice_participation_sessions
WHERE livekit_room_sid = sqlc.arg(livekit_room_sid)
  AND left_at IS NULL;

-- name: ListOpenParticipationSIDsByRoomID :many
SELECT livekit_participant_sid
FROM voice_participation_sessions
WHERE room_id = sqlc.arg(room_id)
  AND left_at IS NULL;

-- name: CloseVoiceRoomSession :exec
UPDATE voice_room_sessions
SET ended_at = GREATEST(started_at, sqlc.arg(ended_at)::timestamptz),
    duration_seconds = GREATEST(0, EXTRACT(EPOCH FROM (sqlc.arg(ended_at)::timestamptz - started_at))::integer),
    close_reason = sqlc.arg(close_reason)
WHERE livekit_room_sid = sqlc.arg(livekit_room_sid)
  AND ended_at IS NULL;

-- name: CloseOpenVoiceRoomSessionsByRoomID :exec
UPDATE voice_room_sessions
SET ended_at = GREATEST(started_at, sqlc.arg(ended_at)::timestamptz),
    duration_seconds = GREATEST(0, EXTRACT(EPOCH FROM (sqlc.arg(ended_at)::timestamptz - started_at))::integer),
    close_reason = sqlc.arg(close_reason)
WHERE room_id = sqlc.arg(room_id)
  AND ended_at IS NULL;

-- name: UpsertActivityDailyAdd :exec
INSERT INTO activity_daily (day_utc, user_id, server_id, room_id, metric, value)
VALUES (
    sqlc.arg(day_utc),
    sqlc.arg(user_id),
    sqlc.arg(server_id),
    sqlc.arg(room_id),
    sqlc.arg(metric),
    sqlc.arg(value)
)
ON CONFLICT (day_utc, user_id, server_id, room_id, metric) DO UPDATE SET
    value = activity_daily.value + EXCLUDED.value;

-- name: UpsertActivityDailyAppOpen :exec
INSERT INTO activity_daily (day_utc, user_id, server_id, room_id, metric, value)
VALUES (
    sqlc.arg(day_utc),
    sqlc.arg(user_id),
    sqlc.arg(server_id),
    sqlc.arg(room_id),
    sqlc.arg(metric),
    1
)
ON CONFLICT (day_utc, user_id, server_id, room_id, metric) DO UPDATE SET
    value = GREATEST(activity_daily.value, 1);

-- name: UpdateUserTimezone :exec
UPDATE users
SET timezone = sqlc.arg(timezone)
WHERE id = sqlc.arg(id);

-- name: GetUserTimezone :one
SELECT timezone
FROM users
WHERE id = sqlc.arg(id);

-- name: TrackingHealthStats :one
SELECT
    MAX(joined_at) AS last_joined_at,
    COUNT(*) FILTER (WHERE left_at IS NULL AND joined_at < NOW() - INTERVAL '24 hours') AS stale_open_count,
    COUNT(*) FILTER (WHERE open_source = 'webhook' AND joined_at >= NOW() - INTERVAL '24 hours') AS webhook_opens_24h,
    COUNT(*) FILTER (WHERE open_source = 'hydrate' AND joined_at >= NOW() - INTERVAL '24 hours') AS hydrate_opens_24h
FROM voice_participation_sessions;
