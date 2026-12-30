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
	popAllScript = redis.NewScript(`
local vals = redis.call('HGETALL', KEYS[1])
if #vals > 0 then
  redis.call('DEL', KEYS[1])
end
return vals
`)
	popFieldScript = redis.NewScript(`
local val = redis.call('HGET', KEYS[1], ARGV[1])
if val then
  redis.call('HDEL', KEYS[1], ARGV[1])
end
return val
`)
	restoreFieldScript = redis.NewScript(`
local ttl = tonumber(ARGV[1])
local set = redis.call('HSETNX', KEYS[1], ARGV[2], ARGV[3])
if set == 1 or redis.call('EXISTS', KEYS[1]) == 1 then
  redis.call('EXPIRE', KEYS[1], ttl)
end
return set
`)
	popKeyScript = redis.NewScript(`
local val = redis.call('GET', KEYS[1])
if val then
  redis.call('DEL', KEYS[1])
end
return val
`)
	restoreKeyScript = redis.NewScript(`
local set = redis.call('SET', KEYS[1], ARGV[1], 'NX', 'EX', tonumber(ARGV[2]))
if set then
  return 1
end
return 0
`)
	deleteKeyIfMatchScript = redis.NewScript(`
local val = redis.call('GET', KEYS[1])
if val == ARGV[1] then
  redis.call('DEL', KEYS[1])
  return 1
end
return 0
`)
	swapKeyScript = redis.NewScript(`
local prev = redis.call('GET', KEYS[1])
redis.call('SET', KEYS[1], ARGV[1], 'EX', ARGV[2])
return prev
`)
	restoreAllScript = redis.NewScript(`
local ttl = tonumber(ARGV[1])
local restored = 0
for i = 2, #ARGV, 2 do
  if redis.call('HSETNX', KEYS[1], ARGV[i], ARGV[i + 1]) == 1 then
    restored = 1
  end
end
if restored == 1 or redis.call('EXISTS', KEYS[1]) == 1 then
  redis.call('EXPIRE', KEYS[1], ttl)
end
return restored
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
	PopState(ctx context.Context, participantSID, field string) (time.Time, bool, error)
	RestoreState(ctx context.Context, participantSID, field string, startedAt time.Time) error
	PopAll(ctx context.Context, participantSID string) (ActiveStateSnapshot, error)
	RestoreAll(ctx context.Context, participantSID string, snap ActiveStateSnapshot) error
	PopAwayParticipant(ctx context.Context, userID uuid.UUID) (string, bool, error)
	RestoreAwayParticipant(ctx context.Context, userID uuid.UUID, participantSID string) error
	SwapAwayParticipant(ctx context.Context, userID uuid.UUID, participantSID string) (string, bool, error)
	DeleteAwayParticipantIfMatch(ctx context.Context, userID uuid.UUID, expectedSID string) (bool, error)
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

func (s *KVActiveStateStore) PeekState(ctx context.Context, participantSID, field string) (time.Time, bool, error) {
	raw, err := s.client.HGet(ctx, s.participantKey(participantSID), field).Result()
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

func (s *KVActiveStateStore) PopState(ctx context.Context, participantSID, field string) (time.Time, bool, error) {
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

func (s *KVActiveStateStore) RestoreState(ctx context.Context, participantSID, field string, startedAt time.Time) error {
	ttlSeconds := int64(activeStateTTL / time.Second)
	millis := strconv.FormatInt(startedAt.UTC().UnixMilli(), 10)
	return restoreFieldScript.Run(ctx, s.client, []string{s.participantKey(participantSID)}, ttlSeconds, field, millis).Err()
}

func (s *KVActiveStateStore) PopAll(ctx context.Context, participantSID string) (ActiveStateSnapshot, error) {
	raw, err := popAllScript.Run(ctx, s.client, []string{s.participantKey(participantSID)}).StringSlice()
	if err != nil {
		return ActiveStateSnapshot{}, err
	}
	values := make(map[string]string, len(raw)/2)
	for i := 0; i+1 < len(raw); i += 2 {
		values[raw[i]] = raw[i+1]
	}
	return ActiveStateSnapshot{
		ScreenShareStartedAt: optionalMillis(values[FieldScreenShareStartedAt]),
		CameraStartedAt:      optionalMillis(values[FieldCameraStartedAt]),
		AwayStartedAt:        optionalMillis(values[FieldAwayStartedAt]),
	}, nil
}

func (s *KVActiveStateStore) RestoreAll(ctx context.Context, participantSID string, snap ActiveStateSnapshot) error {
	args := []any{int64(activeStateTTL / time.Second)}
	if snap.ScreenShareStartedAt != nil {
		args = append(args, FieldScreenShareStartedAt, strconv.FormatInt(snap.ScreenShareStartedAt.UTC().UnixMilli(), 10))
	}
	if snap.CameraStartedAt != nil {
		args = append(args, FieldCameraStartedAt, strconv.FormatInt(snap.CameraStartedAt.UTC().UnixMilli(), 10))
	}
	if snap.AwayStartedAt != nil {
		args = append(args, FieldAwayStartedAt, strconv.FormatInt(snap.AwayStartedAt.UTC().UnixMilli(), 10))
	}
	if len(args) == 1 {
		return nil
	}
	return restoreAllScript.Run(ctx, s.client, []string{s.participantKey(participantSID)}, args...).Err()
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

func (s *KVActiveStateStore) RestoreAwayParticipant(ctx context.Context, userID uuid.UUID, participantSID string) error {
	ttlSeconds := int64(activeStateTTL / time.Second)
	return restoreKeyScript.Run(ctx, s.client, []string{s.awaySIDKey(userID)}, participantSID, ttlSeconds).Err()
}

func (s *KVActiveStateStore) SwapAwayParticipant(ctx context.Context, userID uuid.UUID, participantSID string) (string, bool, error) {
	ttlSeconds := int64(activeStateTTL / time.Second)
	prev, err := swapKeyScript.Run(ctx, s.client, []string{s.awaySIDKey(userID)}, participantSID, ttlSeconds).Text()
	if errors.Is(err, redis.Nil) || prev == "" {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return prev, true, nil
}

func (s *KVActiveStateStore) DeleteAwayParticipantIfMatch(ctx context.Context, userID uuid.UUID, expectedSID string) (bool, error) {
	deleted, err := deleteKeyIfMatchScript.Run(ctx, s.client, []string{s.awaySIDKey(userID)}, expectedSID).Int64()
	if err != nil {
		return false, err
	}
	return deleted == 1, nil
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
