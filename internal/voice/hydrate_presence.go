package voice

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/Luzin7/vozzera-backend/internal/shared/realtime"
	"github.com/google/uuid"
)

const (
	hydrationTimeout        = 5 * time.Second
	roomHydrationTimeout    = 1 * time.Second
	emptyConfirmationCycles = 2
)

var errPresenceRevisionConflict = errors.New("presença alterada durante a reconciliação")

type HydratePresenceService struct {
	lister               RoomLister
	state                VoiceRoomState
	events               *awayEvents
	timeout              time.Duration
	cursor               int
	emptyObservations    map[uuid.UUID]int
	pendingRooms         map[uuid.UUID]LiveKitRoom
	vanishedObservations map[uuid.UUID]int
	tracker              Tracker
}

func NewHydratePresenceService(lister RoomLister, state VoiceRoomState, publisher realtime.Publisher, tracker Tracker) *HydratePresenceService {
	return &HydratePresenceService{
		lister:               lister,
		state:                state,
		events:               newAwayEvents(state, publisher),
		timeout:              hydrationTimeout,
		emptyObservations:    make(map[uuid.UUID]int),
		pendingRooms:         make(map[uuid.UUID]LiveKitRoom),
		vanishedObservations: make(map[uuid.UUID]int),
		tracker:              tracker,
	}
}

type hydrationTally struct {
	rooms           int
	participants    int
	emptyPending    int
	skippedBudget   int
	vanished        int
	vanishedPending int
	failed          int
	touchFailed     int
	invalidRooms    int
}

type roomReconcile struct {
	participants int
	emptyPending bool
	touchFailed  bool
}

type vanishedSweep struct {
	vanished int
	pending  int
	failed   int
}

func (s *HydratePresenceService) Execute(ctx context.Context) error {
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()

	tally, err := s.hydrateRooms(ctx)

	log.Printf("voice.hydrate level=%s rooms=%d participants=%d empty_pending=%d skipped_budget=%d vanished=%d vanished_pending=%d failed=%d touch_failed=%d invalid_rooms=%d duration_ms=%d",
		hydrationLogLevel(tally, err), tally.rooms, tally.participants, tally.emptyPending, tally.skippedBudget, tally.vanished, tally.vanishedPending, tally.failed, tally.touchFailed, tally.invalidRooms, time.Since(start).Milliseconds())
	return err
}

func (s *HydratePresenceService) RecheckPending(ctx context.Context) error {
	if len(s.pendingRooms) == 0 {
		return nil
	}

	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()

	var failures []error
	resolved := 0
	pending := make([]LiveKitRoom, 0, len(s.pendingRooms))
	for _, room := range s.pendingRooms {
		pending = append(pending, room)
	}
	for _, room := range pending {
		if ctx.Err() != nil {
			break
		}
		roomID, err := uuid.Parse(room.Name)
		if err != nil {
			continue
		}
		if _, err := s.reconcileRoom(ctx, room, roomID); err != nil {
			log.Printf("voice.recheck level=error room_id=%s err=%q", roomID, err)
			failures = append(failures, fmt.Errorf("sala %s: %w", roomID, err))
			continue
		}
		if _, stillPending := s.pendingRooms[roomID]; !stillPending {
			resolved++
		}
	}

	log.Printf("voice.recheck level=%s pending=%d resolved=%d failed=%d duration_ms=%d",
		recheckLogLevel(failures), len(pending), resolved, len(failures), time.Since(start).Milliseconds())
	return errors.Join(failures...)
}

func recheckLogLevel(failures []error) string {
	if len(failures) > 0 {
		return "error"
	}
	return "info"
}

func hydrationLogLevel(tally hydrationTally, err error) string {
	if err != nil || tally.failed > 0 {
		return "error"
	}
	if tally.touchFailed > 0 {
		return "warn"
	}
	return "info"
}

func (s *HydratePresenceService) hydrateRooms(ctx context.Context) (hydrationTally, error) {
	rooms, err := s.lister.ListRooms(ctx)
	if err != nil {
		log.Printf("voice.hydrate level=error step=list_rooms err=%q", err)
		return hydrationTally{}, err
	}

	s.indexRooms(ctx)
	tally, attempted, failures := s.reconcileListedRooms(ctx, rooms)
	s.cursor += attempted

	listed := listedRoomIDs(rooms)
	for roomID := range listed {
		delete(s.vanishedObservations, roomID)
	}
	tracked, err := s.state.RoomsWithState(ctx)
	if err != nil {
		log.Printf("voice.hydrate level=error step=rooms_with_state err=%q", err)
		s.pruneObservations(listed)
		return tally, errors.Join(failures, fmt.Errorf("salas com estado: %w", err))
	}

	sweep, err := s.sweepVanished(ctx, listed, tracked)
	tally.vanished = sweep.vanished
	tally.vanishedPending = sweep.pending
	tally.failed += sweep.failed
	s.pruneObservations(trackedRooms(listed, tracked))
	return tally, errors.Join(failures, err)
}

func (s *HydratePresenceService) reconcileListedRooms(ctx context.Context, rooms []LiveKitRoom) (hydrationTally, int, error) {
	var tally hydrationTally
	var failures []error
	ordered := s.rotateRooms(rooms)
	attempted := 0
	for i, room := range ordered {
		if ctx.Err() != nil {
			tally.skippedBudget += len(ordered) - i
			break
		}

		roomID, err := uuid.Parse(room.Name)
		if err != nil {
			tally.invalidRooms++
			continue
		}

		attempted++
		result, err := s.reconcileRoom(ctx, room, roomID)
		if result.touchFailed {
			tally.touchFailed++
		}
		if err != nil {
			if ctx.Err() != nil {
				tally.skippedBudget += len(ordered) - i
				break
			}
			log.Printf("voice.hydrate level=error room_id=%s err=%q", roomID, err)
			tally.failed++
			failures = append(failures, fmt.Errorf("sala %s: %w", roomID, err))
			continue
		}

		tally.rooms++
		tally.participants += result.participants
		if result.emptyPending {
			tally.emptyPending++
		}
	}
	return tally, attempted, errors.Join(failures...)
}

func (s *HydratePresenceService) indexRooms(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, kvOperationTimeout)
	defer cancel()

	indexed, err := s.state.IndexRoomsFromPresence(ctx)
	if err != nil {
		log.Printf("voice.hydrate level=error step=index_rooms err=%q", err)
		return
	}
	if indexed > 0 {
		log.Printf("voice.hydrate level=info step=index_rooms rooms=%d", indexed)
	}
}

func (s *HydratePresenceService) sweepVanished(ctx context.Context, listed map[uuid.UUID]struct{}, tracked []uuid.UUID) (vanishedSweep, error) {
	var sweep vanishedSweep
	var failures []error
	for _, roomID := range tracked {
		if _, ok := listed[roomID]; ok {
			continue
		}
		delete(s.emptyObservations, roomID)
		s.vanishedObservations[roomID]++
		if s.vanishedObservations[roomID] < emptyConfirmationCycles {
			sweep.pending++
			continue
		}
		if err := s.sweepRoom(ctx, roomID); err != nil {
			log.Printf("voice.hydrate level=error step=vanished room_id=%s err=%q", roomID, err)
			failures = append(failures, fmt.Errorf("sala ausente %s: %w", roomID, err))
			sweep.failed++
			continue
		}
		delete(s.vanishedObservations, roomID)
		sweep.vanished++
	}
	return sweep, errors.Join(failures...)
}

func (s *HydratePresenceService) sweepRoom(ctx context.Context, roomID uuid.UUID) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), kvOperationTimeout)
	defer cancel()

	snapshot, err := s.state.Snapshot(ctx, roomID)
	if err != nil {
		return err
	}
	s.announceRemovedAway(ctx, roomID, snapshot.Away, "room_gone")
	s.announcePresence(ctx, roomID, nil, nil)

	finishCtx, finishCancel := context.WithTimeout(context.WithoutCancel(ctx), kvOperationTimeout)
	defer finishCancel()
	_, err = s.state.Finish(finishCtx, roomID)
	if err == nil {
		logTrackingFailure("room_gone", roomID, "", s.tracker.OnRoomGone(ctx, TrackGoneEvent{RoomID: roomID, At: time.Now().UTC()}))
	}
	return err
}

func listedRoomIDs(rooms []LiveKitRoom) map[uuid.UUID]struct{} {
	listed := make(map[uuid.UUID]struct{}, len(rooms))
	for _, room := range rooms {
		roomID, err := uuid.Parse(room.Name)
		if err != nil {
			continue
		}
		listed[roomID] = struct{}{}
	}
	return listed
}

func trackedRooms(listed map[uuid.UUID]struct{}, tracked []uuid.UUID) map[uuid.UUID]struct{} {
	keep := make(map[uuid.UUID]struct{}, len(listed)+len(tracked))
	for roomID := range listed {
		keep[roomID] = struct{}{}
	}
	for _, roomID := range tracked {
		keep[roomID] = struct{}{}
	}
	return keep
}

func (s *HydratePresenceService) reconcileRoom(ctx context.Context, room LiveKitRoom, roomID uuid.UUID) (result roomReconcile, err error) {
	ctx, cancel := context.WithTimeout(ctx, roomHydrationTimeout)
	defer cancel()

	revision, err := s.state.PresenceRevision(ctx, roomID)
	if err != nil {
		return result, err
	}

	result.touchFailed = !s.touchRoom(ctx, roomID)

	observed, err := s.lister.ListParticipants(ctx, room.Name)
	if err != nil {
		return result, err
	}

	participants := withUUIDIdentity(observed)
	empty := len(participants) == 0
	applyEmpty := empty && s.emptyObservations[roomID]+1 >= emptyConfirmationCycles

	hydrated, err := s.state.HydrateRoom(ctx, RoomHydration{
		RoomID:           roomID,
		Participants:     participants,
		CreatedAt:        room.CreatedAt,
		ExpectedRevision: revision,
		PreserveEmpty:    empty && !applyEmpty,
	})
	if err != nil {
		return result, err
	}
	if hydrated.Written && !s.touchRoom(ctx, roomID) {
		result.touchFailed = true
	}
	if hydrated.Conflict {
		s.announceConflictState(ctx, roomID)
		return result, errPresenceRevisionConflict
	}

	s.announceRemovedAway(ctx, roomID, hydrated.RemovedAway, "room_empty")

	if hydrated.Written && room.CreatedAt.IsZero() {
		log.Printf("voice.session level=warn cause=missing_room_creation_time step=hydrate room_id=%s", roomID)
	}

	s.announcePresence(ctx, roomID, participants, hydrated.SessionStartedAt)
	s.reconcileTracking(ctx, room, roomID, participants, applyEmpty)

	if s.trackEmptyObservation(roomID, empty, applyEmpty) {
		s.pendingRooms[roomID] = room
		result.emptyPending = true
		return result, nil
	}
	delete(s.pendingRooms, roomID)
	result.participants = len(participants)
	return result, nil
}

func (s *HydratePresenceService) trackEmptyObservation(roomID uuid.UUID, empty, applyEmpty bool) bool {
	if !empty {
		delete(s.emptyObservations, roomID)
		return false
	}
	if !applyEmpty {
		s.emptyObservations[roomID]++
		return true
	}
	delete(s.emptyObservations, roomID)
	return false
}

func (s *HydratePresenceService) announcePresence(ctx context.Context, roomID uuid.UUID, participants []Participant, startedAt *time.Time) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), publishTimeout)
	defer cancel()

	publishedAt := startedAt
	if len(participants) == 0 {
		publishedAt = nil
	}
	s.events.publishPresence(ctx, roomID, realtime.PresenceSnapshot, participants)
	s.events.publishSession(ctx, roomID, publishedAt)
}

func (s *HydratePresenceService) announceConflictState(ctx context.Context, roomID uuid.UUID) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), kvOperationTimeout)
	defer cancel()

	snapshot, err := s.state.Snapshot(ctx, roomID)
	if err != nil {
		log.Printf("voice.hydrate level=error step=conflict_snapshot room_id=%s err=%q", roomID, err)
		return
	}
	s.announcePresence(ctx, roomID, snapshot.Participants, snapshot.SessionStartedAt)
}

func (s *HydratePresenceService) touchRoom(ctx context.Context, roomID uuid.UUID) bool {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), kvOperationTimeout)
	defer cancel()

	if err := s.state.TouchRoom(ctx, roomID); err != nil {
		log.Printf("voice.room.ttl level=error room_id=%s err=%q", roomID, err)
		return false
	}
	return true
}

func (s *HydratePresenceService) rotateRooms(rooms []LiveKitRoom) []LiveKitRoom {
	if len(rooms) < 2 {
		return rooms
	}

	offset := s.cursor % len(rooms)
	if offset == 0 {
		return rooms
	}
	ordered := make([]LiveKitRoom, 0, len(rooms))
	ordered = append(ordered, rooms[offset:]...)
	return append(ordered, rooms[:offset]...)
}

func (s *HydratePresenceService) pruneObservations(seen map[uuid.UUID]struct{}) {
	for _, observations := range []map[uuid.UUID]int{s.emptyObservations, s.vanishedObservations} {
		for roomID := range observations {
			if _, ok := seen[roomID]; !ok {
				delete(observations, roomID)
			}
		}
	}
	for roomID := range s.pendingRooms {
		if _, ok := seen[roomID]; !ok {
			delete(s.pendingRooms, roomID)
		}
	}
}

func (s *HydratePresenceService) announceRemovedAway(ctx context.Context, roomID uuid.UUID, removed []AwayEntry, cause string) {
	if len(removed) == 0 {
		return
	}
	s.events.publishAwayList(ctx, roomID, nil)
	for _, entry := range removed {
		logAwayCleared(entry, cause)
		s.events.publishEnded(ctx, roomID, entry.UserID, AwayEndedRoomEmpty)
	}
}

func (s *HydratePresenceService) reconcileTracking(ctx context.Context, room LiveKitRoom, roomID uuid.UUID, participants []Participant, applyEmpty bool) {
	now := time.Now().UTC()
	if applyEmpty {
		logTrackingFailure("room_empty", roomID, room.SID, s.tracker.OnRoomGone(ctx, TrackGoneEvent{RoomSID: room.SID, RoomID: roomID, At: now}))
		return
	}
	if room.SID == "" {
		return
	}
	active := make([]TrackActiveParticipant, 0, len(participants))
	for _, p := range participants {
		userID, err := uuid.Parse(p.UserID)
		if err != nil {
			continue
		}
		active = append(active, TrackActiveParticipant{SID: p.SID, UserID: userID})
	}
	err := s.tracker.OnReconcileRoom(ctx, TrackReconcileEvent{
		RoomSID:       room.SID,
		RoomID:        roomID,
		RoomCreatedAt: room.CreatedAt,
		Participants:  active,
		At:            now,
	})
	logTrackingFailure("reconcile_room", roomID, room.SID, err)
}

func withUUIDIdentity(participants []Participant) []Participant {
	valid := make([]Participant, 0, len(participants))
	for _, p := range participants {
		if _, err := uuid.Parse(p.UserID); err == nil {
			valid = append(valid, p)
		}
	}
	return valid
}
