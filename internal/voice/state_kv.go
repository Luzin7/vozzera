package voice

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

//go:embed scripts/*.lua
var scriptFiles embed.FS

const (
	kvOperationTimeout = 2 * time.Second
	instanceTTL        = 30 * time.Second
	roomStateTTL       = 30 * time.Minute
	roomScanBatch      = 500
	roomSeedBatches    = 50
)

var errUnexpectedScriptReply = errors.New("resposta inesperada do script do key value")

var errPresenceRevisionInvalid = errors.New("revisão de presença inválida")

var errRoomSeedIncomplete = errors.New("indexação de salas incompleta")

var errRoomSeedCursorInvalid = errors.New("cursor de indexação de salas inválido")

func roomStateTTLSeconds() int64 {
	return int64(roomStateTTL / time.Second)
}

type kvScripts struct {
	presenceJoin  *redis.Script
	presenceLeave *redis.Script
	roomFinished  *redis.Script
	awayEnter     *redis.Script
	awayLeave     *redis.Script
	awayRelease   *redis.Script
	awaySweep     *redis.Script
	hydrateRoom   *redis.Script
}

func loadScript(name string) *redis.Script {
	source, err := scriptFiles.ReadFile("scripts/" + name + ".lua")
	if err != nil {
		panic(fmt.Sprintf("script %s ausente do binário: %v", name, err))
	}
	return redis.NewScript(string(source))
}

func loadScripts() kvScripts {
	return kvScripts{
		presenceJoin:  loadScript("presence_join"),
		presenceLeave: loadScript("presence_leave"),
		roomFinished:  loadScript("room_finished"),
		awayEnter:     loadScript("away_enter"),
		awayLeave:     loadScript("away_leave"),
		awayRelease:   loadScript("away_release"),
		awaySweep:     loadScript("away_sweep"),
		hydrateRoom:   loadScript("hydrate_room"),
	}
}

type kvParticipant struct {
	UserID    string `json:"user_id"`
	Username  string `json:"username"`
	Streaming bool   `json:"streaming,omitempty"`
}

type kvAwayEntry struct {
	Username   string `json:"username"`
	Since      int64  `json:"since"`
	ConnID     string `json:"conn_id"`
	InstanceID string `json:"instance_id"`
}

type kvVoiceRoomState struct {
	client            *redis.Client
	prefix            string
	scripts           kvScripts
	seedBatchesPerRun int
}

var _ VoiceRoomState = (*kvVoiceRoomState)(nil)

func NewKVVoiceRoomState(client *redis.Client, keyPrefix string) VoiceRoomState {
	return &kvVoiceRoomState{client: client, prefix: keyPrefix, scripts: loadScripts(), seedBatchesPerRun: roomSeedBatches}
}

func (s *kvVoiceRoomState) presenceKey(roomID uuid.UUID) string {
	return s.prefix + ":room:" + roomID.String() + ":presence"
}

func (s *kvVoiceRoomState) revisionKey(roomID uuid.UUID) string {
	return s.prefix + ":room:" + roomID.String() + ":presence:rev"
}

func (s *kvVoiceRoomState) sessionKey(roomID uuid.UUID) string {
	return s.prefix + ":room:" + roomID.String() + ":session"
}

func (s *kvVoiceRoomState) awayKey(roomID uuid.UUID) string {
	return s.prefix + ":room:" + roomID.String() + ":away"
}

func (s *kvVoiceRoomState) indexKey() string {
	return s.prefix + ":away:index"
}

func (s *kvVoiceRoomState) roomsKey() string {
	return s.prefix + ":rooms"
}

func (s *kvVoiceRoomState) roomsSeedKey() string {
	return s.prefix + ":rooms:seed"
}

func (s *kvVoiceRoomState) roomsSeededKey() string {
	return s.prefix + ":rooms:seeded"
}

func (s *kvVoiceRoomState) instanceKey(instanceID uuid.UUID) string {
	return s.prefix + ":instance:" + instanceID.String()
}

func (s *kvVoiceRoomState) epochKey() string {
	return s.prefix + ":epoch"
}

func (s *kvVoiceRoomState) run(ctx context.Context, script *redis.Script, keys []string, args ...any) ([]any, error) {
	ctx, cancel := context.WithTimeout(ctx, kvOperationTimeout)
	defer cancel()

	return script.Run(ctx, s.client, keys, args...).Slice()
}

func (s *kvVoiceRoomState) Join(ctx context.Context, in JoinInput) (JoinResult, error) {
	roomID, p, at := in.RoomID, in.Participant, in.At
	value, err := json.Marshal(kvParticipant{UserID: p.UserID, Username: p.Username, Streaming: p.Streaming})
	if err != nil {
		return JoinResult{}, err
	}

	sessionMillis, origin := sessionOrigin(in.RoomCreatedAt, at)
	reply, err := s.run(ctx, s.scripts.presenceJoin,
		[]string{s.presenceKey(roomID), s.indexKey(), s.sessionKey(roomID), s.revisionKey(roomID), s.roomsKey()},
		p.SID, string(value), p.UserID, at.UnixMilli(), s.prefix, sessionMillis, origin, roomStateTTLSeconds(), roomID.String())
	if err != nil {
		return JoinResult{}, err
	}
	if len(reply) != 5 {
		return JoinResult{}, errUnexpectedScriptReply
	}

	participants, err := participantsFromFlat(reply[0])
	if err != nil {
		return JoinResult{}, err
	}
	cleared, err := clearedAwayFrom(reply[1], reply[2], p.UserID)
	if err != nil {
		return JoinResult{}, err
	}
	startedAt, err := sessionTimeFromStored(reply[3])
	if err != nil {
		return JoinResult{}, err
	}
	isNew, err := boolFlagFrom(reply[4])
	if err != nil {
		return JoinResult{}, err
	}
	return JoinResult{Participants: participants, ClearedAway: cleared, SessionStartedAt: startedAt, IsNew: isNew}, nil
}

func (s *kvVoiceRoomState) Leave(ctx context.Context, in LeaveInput) (LeaveResult, error) {
	roomID, sid := in.RoomID, in.SID
	sessionMillis, origin := sessionOrigin(in.RoomCreatedAt, in.At)
	reply, err := s.run(ctx, s.scripts.presenceLeave,
		[]string{s.presenceKey(roomID), s.awayKey(roomID), s.indexKey(), s.sessionKey(roomID), s.revisionKey(roomID), s.roomsKey()},
		sid, roomID.String(), sessionMillis, origin, roomStateTTLSeconds())
	if err != nil {
		return LeaveResult{}, err
	}
	if len(reply) != 5 {
		return LeaveResult{}, errUnexpectedScriptReply
	}

	removed, _ := reply[0].(int64)
	participants, err := participantsFromFlat(reply[1])
	if err != nil {
		return LeaveResult{}, err
	}
	removedAway, err := awayEntriesInRoomFromFlat(roomID, reply[2])
	if err != nil {
		return LeaveResult{}, err
	}
	active, err := activeCountFrom(reply[3])
	if err != nil {
		return LeaveResult{}, err
	}
	startedAt, err := sessionTimeFromStored(reply[4])
	if err != nil {
		return LeaveResult{}, err
	}
	return LeaveResult{Participants: participants, Left: removed == 1, Emptied: active == 0, RemovedAway: removedAway, SessionStartedAt: startedAt}, nil
}

func (s *kvVoiceRoomState) Finish(ctx context.Context, roomID uuid.UUID) ([]AwayEntry, error) {
	reply, err := s.run(ctx, s.scripts.roomFinished,
		[]string{s.presenceKey(roomID), s.awayKey(roomID), s.indexKey(), s.sessionKey(roomID), s.revisionKey(roomID), s.roomsKey()},
		roomID.String(), roomStateTTLSeconds())
	if err != nil {
		return nil, err
	}
	return awayEntriesInRoomFromFlat(roomID, any(reply))
}

func (s *kvVoiceRoomState) Snapshot(ctx context.Context, roomID uuid.UUID) (RoomSnapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, kvOperationTimeout)
	defer cancel()

	pipe := s.client.TxPipeline()
	presence := pipe.HGetAll(ctx, s.presenceKey(roomID))
	away := pipe.HGetAll(ctx, s.awayKey(roomID))
	session := pipe.Get(ctx, s.sessionKey(roomID))
	if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redis.Nil) {
		return RoomSnapshot{}, err
	}

	participants, err := participantsFromMap(presence.Val())
	if err != nil {
		return RoomSnapshot{}, err
	}
	entries, err := awayEntriesFromMap(roomID, away.Val())
	if err != nil {
		return RoomSnapshot{}, err
	}
	startedAt, err := sessionTimeFromStored(session.Val())
	if err != nil {
		return RoomSnapshot{}, err
	}
	return RoomSnapshot{Participants: participants, Away: entries, SessionStartedAt: startedAt}, nil
}

func (s *kvVoiceRoomState) EnterAway(ctx context.Context, entry AwayEntry) (EnterAwayResult, error) {
	value, err := json.Marshal(kvAwayEntry{
		Username:   entry.Username,
		Since:      entry.Since.UnixMilli(),
		ConnID:     entry.Owner.ConnID.String(),
		InstanceID: entry.Owner.InstanceID.String(),
	})
	if err != nil {
		return EnterAwayResult{}, err
	}

	reply, err := s.run(ctx, s.scripts.awayEnter,
		[]string{s.presenceKey(entry.RoomID), s.awayKey(entry.RoomID), s.indexKey(), s.revisionKey(entry.RoomID)},
		entry.UserID.String(), string(value), entry.RoomID.String(), s.prefix, roomStateTTLSeconds())
	if err != nil {
		return EnterAwayResult{}, err
	}
	if len(reply) != 2 {
		return EnterAwayResult{}, errUnexpectedScriptReply
	}

	status, _ := reply[0].(string)
	if status != "accepted" {
		return EnterAwayResult{}, nil
	}
	return EnterAwayResult{Accepted: true, MovedFrom: optionalUUID(reply[1])}, nil
}

func (s *kvVoiceRoomState) LeaveAway(ctx context.Context, userID uuid.UUID) (*AwayEntry, error) {
	reply, err := s.run(ctx, s.scripts.awayLeave, []string{s.indexKey()}, userID.String(), s.prefix)
	if err != nil {
		return nil, err
	}
	return removedAwayFrom(reply, userID)
}

func (s *kvVoiceRoomState) ReleaseAway(ctx context.Context, userID uuid.UUID, owner AwayOwner) (*AwayEntry, error) {
	reply, err := s.run(ctx, s.scripts.awayRelease, []string{s.indexKey()},
		userID.String(), owner.ConnID.String(), owner.InstanceID.String(), s.prefix)
	if err != nil {
		return nil, err
	}
	return removedAwayFrom(reply, userID)
}

func (s *kvVoiceRoomState) SweepDeadOwners(ctx context.Context) ([]AwayEntry, error) {
	reply, err := s.run(ctx, s.scripts.awaySweep, []string{s.indexKey()}, s.prefix, sweepMaxEntries)
	if err != nil {
		return nil, err
	}

	entries := make([]AwayEntry, 0, len(reply)/3)
	for i := 0; i+2 < len(reply); i += 3 {
		roomID, roomErr := uuid.Parse(asString(reply[i]))
		userID, userErr := uuid.Parse(asString(reply[i+1]))
		if roomErr != nil || userErr != nil {
			return nil, errUnexpectedScriptReply
		}
		entry, err := awayEntryFromJSON(roomID, userID, asString(reply[i+2]))
		if err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

func (s *kvVoiceRoomState) PresenceRevision(ctx context.Context, roomID uuid.UUID) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, kvOperationTimeout)
	defer cancel()

	value, err := s.client.Get(ctx, s.revisionKey(roomID)).Result()
	if errors.Is(err, redis.Nil) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	revision, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return 0, errPresenceRevisionInvalid
	}
	return revision, nil
}

func (s *kvVoiceRoomState) HydrateRoom(ctx context.Context, in RoomHydration) (HydrateResult, error) {
	sessionMillis, origin := sessionOrigin(in.CreatedAt, time.Now())
	preserveEmpty := 0
	if in.PreserveEmpty {
		preserveEmpty = 1
	}
	args := make([]any, 0, len(in.Participants)*2+6)
	args = append(args, sessionMillis, origin, in.ExpectedRevision, preserveEmpty, in.RoomID.String(), roomStateTTLSeconds())
	for _, p := range in.Participants {
		value, err := json.Marshal(kvParticipant{UserID: p.UserID, Username: p.Username, Streaming: p.Streaming})
		if err != nil {
			return HydrateResult{}, err
		}
		args = append(args, p.SID, string(value))
	}

	keys := []string{
		s.presenceKey(in.RoomID),
		s.sessionKey(in.RoomID),
		s.revisionKey(in.RoomID),
		s.awayKey(in.RoomID),
		s.indexKey(),
		s.roomsKey(),
	}
	reply, err := s.run(ctx, s.scripts.hydrateRoom, keys, args...)
	if err != nil {
		return HydrateResult{}, err
	}
	return hydrateResultFrom(reply, in.RoomID)
}

func hydrateResultFrom(reply []any, roomID uuid.UUID) (HydrateResult, error) {
	if len(reply) != 4 {
		return HydrateResult{}, errUnexpectedScriptReply
	}
	written, ok := reply[0].(int64)
	if !ok {
		return HydrateResult{}, errUnexpectedScriptReply
	}
	conflict, ok := reply[2].(int64)
	if !ok {
		return HydrateResult{}, errUnexpectedScriptReply
	}
	startedAt, err := sessionTimeFromStored(reply[1])
	if err != nil {
		return HydrateResult{}, err
	}
	removedAway, err := awayEntriesInRoomFromFlat(roomID, reply[3])
	if err != nil {
		return HydrateResult{}, err
	}
	return HydrateResult{Written: written == 1, Conflict: conflict == 1, SessionStartedAt: startedAt, RemovedAway: removedAway}, nil
}

func (s *kvVoiceRoomState) TouchRoom(ctx context.Context, roomID uuid.UUID) error {
	ctx, cancel := context.WithTimeout(ctx, kvOperationTimeout)
	defer cancel()

	pipe := s.client.Pipeline()
	for _, key := range []string{s.presenceKey(roomID), s.sessionKey(roomID), s.awayKey(roomID), s.revisionKey(roomID)} {
		pipe.Expire(ctx, key, roomStateTTL)
	}
	pipe.Expire(ctx, s.roomsKey(), roomStateTTL)
	_, err := pipe.Exec(ctx)
	return err
}

func (s *kvVoiceRoomState) RoomsWithState(ctx context.Context) ([]uuid.UUID, error) {
	ctx, cancel := context.WithTimeout(ctx, kvOperationTimeout)
	defer cancel()

	values, err := s.client.SMembers(ctx, s.roomsKey()).Result()
	if err != nil {
		return nil, err
	}
	rooms := make([]uuid.UUID, 0, len(values))
	for _, value := range values {
		roomID, parseErr := uuid.Parse(value)
		if parseErr != nil {
			continue
		}
		rooms = append(rooms, roomID)
	}
	alive, err := s.dropRoomsWithoutState(ctx, rooms)
	if err != nil {
		return nil, err
	}
	sort.Slice(alive, func(i, j int) bool { return alive[i].String() < alive[j].String() })
	return alive, nil
}

func (s *kvVoiceRoomState) dropRoomsWithoutState(ctx context.Context, rooms []uuid.UUID) ([]uuid.UUID, error) {
	if len(rooms) == 0 {
		return rooms, nil
	}

	pipe := s.client.Pipeline()
	checks := make([]*redis.IntCmd, len(rooms))
	for i, roomID := range rooms {
		checks[i] = pipe.Exists(ctx, s.presenceKey(roomID), s.sessionKey(roomID), s.awayKey(roomID))
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return nil, err
	}

	alive := make([]uuid.UUID, 0, len(rooms))
	var phantoms []any
	for i, roomID := range rooms {
		if checks[i].Val() > 0 {
			alive = append(alive, roomID)
			continue
		}
		phantoms = append(phantoms, roomID.String())
	}
	if len(phantoms) == 0 {
		return alive, nil
	}
	pipe = s.client.Pipeline()
	pipe.SRem(ctx, s.roomsKey(), phantoms...)
	if _, err := pipe.Exec(ctx); err != nil {
		return nil, err
	}
	return alive, nil
}

func (s *kvVoiceRoomState) IndexRoomsFromPresence(ctx context.Context) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, kvOperationTimeout)
	defer cancel()

	seeded, err := s.client.Exists(ctx, s.roomsSeededKey()).Result()
	if err != nil || seeded > 0 {
		return 0, err
	}
	cursor, err := s.seedCursor(ctx)
	if err != nil {
		return 0, err
	}

	indexed := 0
	for range s.seedBatchesPerRun {
		keys, next, err := s.client.Scan(ctx, cursor, s.prefix+":room:*:presence", roomScanBatch).Result()
		if err != nil {
			return indexed, s.saveSeedCursor(ctx, cursor, err)
		}
		members := s.roomIDsFromPresenceKeys(keys)
		if len(members) > 0 {
			if err := s.addIndexedRooms(ctx, members); err != nil {
				return indexed, s.saveSeedCursor(ctx, cursor, err)
			}
			indexed += len(members)
		}
		cursor = next
		if cursor == 0 {
			return indexed, s.finishSeed(ctx)
		}
	}
	return indexed, s.saveSeedCursor(ctx, cursor, errRoomSeedIncomplete)
}

func (s *kvVoiceRoomState) seedCursor(ctx context.Context) (uint64, error) {
	raw, err := s.client.HGet(ctx, s.roomsSeedKey(), "cursor").Result()
	if errors.Is(err, redis.Nil) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	cursor, parseErr := strconv.ParseUint(raw, 10, 64)
	if parseErr != nil {
		return 0, errRoomSeedCursorInvalid
	}
	return cursor, nil
}

func (s *kvVoiceRoomState) saveSeedCursor(ctx context.Context, cursor uint64, cause error) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), kvOperationTimeout)
	defer cancel()

	pipe := s.client.Pipeline()
	pipe.HSet(ctx, s.roomsSeedKey(), "cursor", strconv.FormatUint(cursor, 10))
	pipe.Expire(ctx, s.roomsSeedKey(), roomStateTTL)
	if _, err := pipe.Exec(ctx); err != nil {
		return errors.Join(cause, err)
	}
	return cause
}

func (s *kvVoiceRoomState) finishSeed(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), kvOperationTimeout)
	defer cancel()

	pipe := s.client.Pipeline()
	pipe.Set(ctx, s.roomsSeededKey(), "1", roomStateTTL)
	pipe.Del(ctx, s.roomsSeedKey())
	_, err := pipe.Exec(ctx)
	return err
}

func (s *kvVoiceRoomState) roomIDsFromPresenceKeys(keys []string) []any {
	members := make([]any, 0, len(keys))
	for _, key := range keys {
		roomID, ok := s.roomIDFromPresenceKey(key)
		if !ok {
			continue
		}
		members = append(members, roomID.String())
	}
	return members
}

func (s *kvVoiceRoomState) roomIDFromPresenceKey(key string) (uuid.UUID, bool) {
	rest, ok := strings.CutPrefix(key, s.prefix+":room:")
	if !ok {
		return uuid.Nil, false
	}
	raw, ok := strings.CutSuffix(rest, ":presence")
	if !ok {
		return uuid.Nil, false
	}
	roomID, err := uuid.Parse(raw)
	if err != nil {
		return uuid.Nil, false
	}
	return roomID, true
}

func (s *kvVoiceRoomState) addIndexedRooms(ctx context.Context, members []any) error {
	pipe := s.client.Pipeline()
	pipe.SAdd(ctx, s.roomsKey(), members...)
	pipe.Expire(ctx, s.roomsKey(), roomStateTTL)
	_, err := pipe.Exec(ctx)
	return err
}

func (s *kvVoiceRoomState) Beat(ctx context.Context, instanceID uuid.UUID) (BeatResult, error) {
	ctx, cancel := context.WithTimeout(ctx, kvOperationTimeout)
	defer cancel()

	pipe := s.client.Pipeline()
	pipe.Set(ctx, s.instanceKey(instanceID), "1", instanceTTL)
	epoch := pipe.SetNX(ctx, s.epochKey(), instanceID.String(), 0)
	if _, err := pipe.Exec(ctx); err != nil {
		return BeatResult{}, err
	}
	return BeatResult{Wiped: epoch.Val()}, nil
}

func activeCountFrom(value any) (int64, error) {
	count, ok := value.(int64)
	if !ok {
		return 0, errUnexpectedScriptReply
	}
	return count, nil
}

func asString(value any) string {
	text, _ := value.(string)
	return text
}

func optionalUUID(value any) *uuid.UUID {
	id, err := uuid.Parse(asString(value))
	if err != nil {
		return nil
	}
	return &id
}

func flatPairs(value any) ([]any, error) {
	flat, ok := value.([]any)
	if !ok || len(flat)%2 != 0 {
		return nil, errUnexpectedScriptReply
	}
	return flat, nil
}

func participantsFromFlat(value any) ([]Participant, error) {
	flat, err := flatPairs(value)
	if err != nil {
		return nil, err
	}

	fields := make(map[string]string, len(flat)/2)
	for i := 0; i < len(flat); i += 2 {
		fields[asString(flat[i])] = asString(flat[i+1])
	}
	return participantsFromMap(fields)
}

func participantsFromMap(fields map[string]string) ([]Participant, error) {
	participants := make([]Participant, 0, len(fields))
	for sid, raw := range fields {
		var stored kvParticipant
		if err := json.Unmarshal([]byte(raw), &stored); err != nil {
			return nil, err
		}
		participants = append(participants, Participant{SID: sid, UserID: stored.UserID, Username: stored.Username, Streaming: stored.Streaming})
	}
	sort.Slice(participants, func(i, j int) bool { return participants[i].SID < participants[j].SID })
	return participants, nil
}

func awayEntryFromJSON(roomID, userID uuid.UUID, raw string) (AwayEntry, error) {
	var stored kvAwayEntry
	if err := json.Unmarshal([]byte(raw), &stored); err != nil {
		return AwayEntry{}, err
	}

	connID, connErr := uuid.Parse(stored.ConnID)
	instanceID, instanceErr := uuid.Parse(stored.InstanceID)
	if err := errors.Join(connErr, instanceErr); err != nil {
		return AwayEntry{}, err
	}
	return AwayEntry{
		RoomID:   roomID,
		UserID:   userID,
		Username: stored.Username,
		Since:    time.UnixMilli(stored.Since).UTC(),
		Owner:    AwayOwner{InstanceID: instanceID, ConnID: connID},
	}, nil
}

func awayEntriesFromMap(roomID uuid.UUID, fields map[string]string) ([]AwayEntry, error) {
	entries := make([]AwayEntry, 0, len(fields))
	for rawUserID, raw := range fields {
		userID, err := uuid.Parse(rawUserID)
		if err != nil {
			return nil, err
		}
		entry, err := awayEntryFromJSON(roomID, userID, raw)
		if err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}
	sort.Slice(entries, func(i, j int) bool {
		if !entries[i].Since.Equal(entries[j].Since) {
			return entries[i].Since.Before(entries[j].Since)
		}
		return entries[i].UserID.String() < entries[j].UserID.String()
	})
	return entries, nil
}

func awayEntriesInRoomFromFlat(roomID uuid.UUID, value any) ([]AwayEntry, error) {
	flat, err := flatPairs(value)
	if err != nil {
		return nil, err
	}

	fields := make(map[string]string, len(flat)/2)
	for i := 0; i < len(flat); i += 2 {
		fields[asString(flat[i])] = asString(flat[i+1])
	}
	return awayEntriesFromMap(roomID, fields)
}

func clearedAwayFrom(roomValue, entryValue any, rawUserID string) (*AwayEntry, error) {
	roomID, err := uuid.Parse(asString(roomValue))
	if err != nil {
		return nil, nil
	}
	userID, err := uuid.Parse(rawUserID)
	if err != nil {
		return nil, err
	}
	entry, err := awayEntryFromJSON(roomID, userID, asString(entryValue))
	if err != nil {
		return nil, err
	}
	return &entry, nil
}

func removedAwayFrom(reply []any, userID uuid.UUID) (*AwayEntry, error) {
	if len(reply) == 0 {
		return nil, nil
	}
	if len(reply) != 2 {
		return nil, errUnexpectedScriptReply
	}

	roomID, err := uuid.Parse(asString(reply[0]))
	if err != nil {
		return nil, errUnexpectedScriptReply
	}
	entry, err := awayEntryFromJSON(roomID, userID, asString(reply[1]))
	if err != nil {
		return nil, err
	}
	return &entry, nil
}

func boolFlagFrom(value any) (bool, error) {
	flag, ok := value.(int64)
	if !ok || (flag != 0 && flag != 1) {
		return false, errUnexpectedScriptReply
	}
	return flag == 1, nil
}
