package tracking

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

const (
	FieldScreenShareStartedAt = "screen_share_started_at"
	FieldCameraStartedAt      = "camera_started_at"
	FieldAwayStartedAt        = "away_started_at"

	activeStateTTL = 24 * time.Hour
)

var (
	popFieldScript = redis.NewScript(`
local val = redis.call('HGET', KEYS[1], ARGV[1])
if val then
  redis.call('HDEL', KEYS[1], ARGV[1])
end
return val
`)
	popKeyScript = redis.NewScript(`
local val = redis.call('GET', KEYS[1])
if val then
  redis.call('DEL', KEYS[1])
end
return val
`)
)

type ActiveStateSnapshot struct {
	ScreenShareStartedAt *time.Time
	CameraStartedAt      *time.Time
	AwayStartedAt        *time.Time
}

func (s ActiveStateSnapshot) DurationsAt(at time.Time) DurationDeltas {
	return DurationDeltas{
		ScreenShareSeconds: elapsedSeconds(s.ScreenShareStartedAt, at),
		CameraSeconds:      elapsedSeconds(s.CameraStartedAt, at),
		AwaySeconds:        elapsedSeconds(s.AwayStartedAt, at),
	}
}

type DurationDeltas struct {
	ScreenShareSeconds int32
	CameraSeconds      int32
	AwaySeconds        int32
}

type ActiveStateStore interface {
	StartState(ctx context.Context, participantSID, field string, at time.Time) (bool, error)
	StopState(ctx context.Context, participantSID, field string, at time.Time) (time.Time, bool, error)
	PeekAll(ctx context.Context, participantSID string) (ActiveStateSnapshot, error)
	ClearAll(ctx context.Context, participantSID string) error
	SetAwayParticipant(ctx context.Context, userID uuid.UUID, participantSID string) error
	PopAwayParticipant(ctx context.Context, userID uuid.UUID) (string, bool, error)
}

type KVActiveStateStore struct {
	client *redis.Client
	prefix string
}

var _ ActiveStateStore = (*KVActiveStateStore)(nil)

func NewKVActiveStateStore(client *redis.Client, keyPrefix string) *KVActiveStateStore {
	return &KVActiveStateStore{client: client, prefix: keyPrefix}
}

func (s *KVActiveStateStore) participantKey(participantSID string) string {
	return s.prefix + ":tracking:participant:" + participantSID
}

func (s *KVActiveStateStore) awaySIDKey(userID uuid.UUID) string {
	return s.prefix + ":tracking:away_sid:" + userID.String()
}

func (s *KVActiveStateStore) StartState(ctx context.Context, participantSID, field string, at time.Time) (bool, error) {
	key := s.participantKey(participantSID)
	millis := strconv.FormatInt(at.UTC().UnixMilli(), 10)
	pipe := s.client.TxPipeline()
	set := pipe.HSetNX(ctx, key, field, millis)
	pipe.Expire(ctx, key, activeStateTTL)
	if _, err := pipe.Exec(ctx); err != nil {
		return false, err
	}
	return set.Val(), nil
}

func (s *KVActiveStateStore) StopState(ctx context.Context, participantSID, field string, _ time.Time) (time.Time, bool, error) {
	raw, err := popFieldScript.Run(ctx, s.client, []string{s.participantKey(participantSID)}, field).Text()
	if errors.Is(err, redis.Nil) || raw == "" {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	startedAt, err := parseMillis(raw)
	if err != nil {
		return time.Time{}, false, err
	}
	return startedAt, true, nil
}

func (s *KVActiveStateStore) PeekAll(ctx context.Context, participantSID string) (ActiveStateSnapshot, error) {
	values, err := s.client.HGetAll(ctx, s.participantKey(participantSID)).Result()
	if err != nil {
		return ActiveStateSnapshot{}, err
	}
	var snap ActiveStateSnapshot
	snap.ScreenShareStartedAt = optionalMillis(values[FieldScreenShareStartedAt])
	snap.CameraStartedAt = optionalMillis(values[FieldCameraStartedAt])
	snap.AwayStartedAt = optionalMillis(values[FieldAwayStartedAt])
	return snap, nil
}

func (s *KVActiveStateStore) ClearAll(ctx context.Context, participantSID string) error {
	return s.client.Del(ctx, s.participantKey(participantSID)).Err()
}

func (s *KVActiveStateStore) SetAwayParticipant(ctx context.Context, userID uuid.UUID, participantSID string) error {
	return s.client.Set(ctx, s.awaySIDKey(userID), participantSID, activeStateTTL).Err()
}

func (s *KVActiveStateStore) PopAwayParticipant(ctx context.Context, userID uuid.UUID) (string, bool, error) {
	sid, err := popKeyScript.Run(ctx, s.client, []string{s.awaySIDKey(userID)}).Text()
	if errors.Is(err, redis.Nil) || sid == "" {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return sid, true, nil
}

func parseMillis(raw string) (time.Time, error) {
	ms, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return time.Time{}, err
	}
	return time.UnixMilli(ms).UTC(), nil
}

func optionalMillis(raw string) *time.Time {
	if raw == "" {
		return nil
	}
	t, err := parseMillis(raw)
	if err != nil {
		return nil
	}
	return &t
}

func elapsedSeconds(startedAt *time.Time, end time.Time) int32 {
	if startedAt == nil {
		return 0
	}
	d := end.UTC().Sub(startedAt.UTC())
	if d <= 0 {
		return 0
	}
	return int32(d / time.Second)
}
