package tracking

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/Luzin7/vozzera-backend/internal/shared/timezone"
	"github.com/google/uuid"
)

const (
	trackingTimeout         = 2 * time.Second
	maxBatchTrackingTimeout = 60 * time.Second

	OpenSourceWebhook = "webhook"
	OpenSourceHydrate = "hydrate"

	CloseSourceWebhook      = "webhook"
	CloseSourceRoomFinished = "room_finished"
	CloseSourceRoomGone     = "room_gone"
	CloseSourceHydrate      = "hydrate"
	CloseSourceSweep        = "sweep"

	CloseReasonRoomFinished = "room_finished"
	CloseReasonRoomGone     = "room_gone"
	CloseReasonSweep        = "sweep"

	PlatformWeb     = "web"
	PlatformPWA     = "pwa"
	PlatformDesktop = "desktop"
	PlatformUnknown = "unknown"

	TrackKindScreenShare = "screen_share"
	TrackKindCamera      = "camera"

	MetricScreenShareStarted = "screen_share_started"
	MetricScreenShareSeconds = "screen_share_seconds"
	MetricCameraStarted      = "camera_started"
	MetricCameraSeconds      = "camera_seconds"
	MetricAwayEntered        = "away_entered"
	MetricAwaySeconds        = "away_seconds"
	MetricAppOpenedWeb       = "app_opened_web"
	MetricAppOpenedPWA       = "app_opened_pwa"
)

type ParticipantJoinedInput struct {
	RoomSID          string
	RoomID           uuid.UUID
	DMConversationID *uuid.UUID
	ParticipantSID   string
	UserID           uuid.UUID
	At               time.Time
	RoomCreatedAt    time.Time
	PeakParticipants int32
	ClientPlatform   string
	OpenSource       string
}

type ParticipantLeftInput struct {
	RoomSID        string
	RoomID         uuid.UUID
	ParticipantSID string
	At             time.Time
	CloseSource    string
}

type RoomFinishedInput struct {
	RoomSID string
	RoomID  uuid.UUID
	At      time.Time
}

type RoomGoneInput struct {
	RoomSID string
	RoomID  uuid.UUID
	At      time.Time
}

type ActiveParticipant struct {
	SID    string
	UserID uuid.UUID
}

type ReconcileRoomInput struct {
	RoomSID       string
	RoomID        uuid.UUID
	RoomCreatedAt time.Time
	Participants  []ActiveParticipant
	At            time.Time
}

type TrackStateInput struct {
	ParticipantSID string
	RoomID         uuid.UUID
	UserID         uuid.UUID
	Kind           string
	Active         bool
	At             time.Time
}

type AwayEnteredInput struct {
	RoomID         uuid.UUID
	PrevRoomID     uuid.UUID
	UserID         uuid.UUID
	ParticipantSID string
	At             time.Time
}

type AwayEndedInput struct {
	RoomID uuid.UUID
	UserID uuid.UUID
	At     time.Time
}

type AppOpenResponse struct {
	Recorded bool   `json:"recorded"`
	Metric   string `json:"metric"`
	DayUTC   string `json:"day_utc"`
}

type Service struct {
	repo   Repository
	states ActiveStateStore
	now    func() time.Time
}

func NewService(repo Repository, states ActiveStateStore) *Service {
	return &Service{repo: repo, states: states, now: time.Now}
}

func (s *Service) RecordParticipantJoined(ctx context.Context, in ParticipantJoinedInput) error {
	opCtx, cancel := detachedCtx(ctx)
	defer cancel()
	return s.recordParticipantJoined(opCtx, in)
}

func (s *Service) recordParticipantJoined(ctx context.Context, in ParticipantJoinedInput) error {
	if in.RoomSID == "" {
		return ErrMissingRoomSID
	}
	if in.ParticipantSID == "" {
		return ErrMissingParticipantSID
	}
	if in.UserID == uuid.Nil {
		return ErrInvalidParticipantID
	}

	at := normalizedTime(in.At, s.now)
	startedAt := roomStartTime(in.RoomCreatedAt, at)
	platform := normalizePlatform(in.ClientPlatform)
	openSource := normalizeOpenSource(in.OpenSource)
	var roomID *uuid.UUID
	if in.DMConversationID == nil && in.RoomID != uuid.Nil {
		id := in.RoomID
		roomID = &id
	}

	err := s.repo.UpsertRoomAndParticipation(ctx, RoomSessionUpsert{
		LiveKitRoomSID:   in.RoomSID,
		RoomID:           roomID,
		DMConversationID: in.DMConversationID,
		StartedAt:        startedAt,
		PeakParticipants: maxInt32(in.PeakParticipants, 1),
	}, ParticipationInsert{
		LiveKitParticipantSID: in.ParticipantSID,
		LiveKitRoomSID:        in.RoomSID,
		RoomID:                roomID,
		DMConversationID:      in.DMConversationID,
		UserID:                in.UserID,
		JoinedAt:              at,
		ClientPlatform:        platform,
		OpenSource:            openSource,
	})
	if err != nil {
		log.Printf("tracking.error level=error step=participant_joined event_type=%s room_id=%s room_sid=%s sid=%s err=%q", openSource, in.RoomID, in.RoomSID, in.ParticipantSID, err)
	}
	return err
}

func (s *Service) RecordParticipantLeft(ctx context.Context, in ParticipantLeftInput) error {
	opCtx, cancel := detachedCtx(ctx)
	defer cancel()
	return s.recordParticipantLeft(opCtx, in)
}

func (s *Service) recordParticipantLeft(ctx context.Context, in ParticipantLeftInput) error {
	if in.ParticipantSID == "" {
		return ErrMissingParticipantSID
	}

	at := normalizedTime(in.At, s.now)
	snap, err := s.states.PopAll(ctx, in.ParticipantSID)
	if err != nil {
		log.Printf("tracking.error level=error step=pop_state event_type=participant_left room_id=%s room_sid=%s sid=%s err=%q", in.RoomID, in.RoomSID, in.ParticipantSID, err)
		return err
	}
	deltas := snap.DurationsAt(at)

	res, err := s.repo.CloseParticipationAndRecordCopresence(ctx, CloseParticipationParams{
		LiveKitParticipantSID: in.ParticipantSID,
		LeftAt:                at,
		Durations:             deltas,
		CloseSource:           normalizeCloseSource(in.CloseSource),
	})
	if err != nil {
		restoreCtx, restoreCancel := detachedCtx(context.Background())
		restoreErr := s.states.RestoreAll(restoreCtx, in.ParticipantSID, snap)
		restoreCancel()
		if restoreErr != nil {
			log.Printf("tracking.error level=error step=restore_state event_type=%s room_id=%s room_sid=%s sid=%s err=%q", in.CloseSource, in.RoomID, in.RoomSID, in.ParticipantSID, restoreErr)
		}
		log.Printf("tracking.error level=error step=participant_left event_type=%s room_id=%s room_sid=%s sid=%s err=%q", in.CloseSource, in.RoomID, in.RoomSID, in.ParticipantSID, err)
		return err
	}

	var clearErr error
	if res.Closed {
		if _, err := s.states.DeleteAwayParticipantIfMatch(ctx, res.UserID, in.ParticipantSID); err != nil {
			log.Printf("tracking.error level=error step=clear_away_sid event_type=%s room_id=%s room_sid=%s sid=%s err=%q", in.CloseSource, in.RoomID, in.RoomSID, in.ParticipantSID, err)
			clearErr = err
		}
		s.recordClosedActivityDurations(ctx, in.RoomID, res.UserID, snap, at)
	}
	return clearErr
}

func (s *Service) RecordRoomFinished(ctx context.Context, in RoomFinishedInput) error {
	if in.RoomSID == "" {
		return ErrMissingRoomSID
	}

	batchCtx, cancel := batchDetachedCtx(ctx)
	defer cancel()

	at := normalizedTime(in.At, s.now)
	listCtx, listCancel := stepCtx(batchCtx)
	openSIDs, err := s.repo.ListOpenParticipationSIDsByRoomSID(listCtx, in.RoomSID)
	listCancel()
	if err != nil {
		log.Printf("tracking.error level=error step=list_open_room_finished room_id=%s room_sid=%s err=%q", in.RoomID, in.RoomSID, err)
		return err
	}
	var failures []error
	for _, sid := range openSIDs {
		partCtx, partCancel := stepCtx(batchCtx)
		err := s.recordParticipantLeft(partCtx, ParticipantLeftInput{
			RoomSID:        in.RoomSID,
			RoomID:         in.RoomID,
			ParticipantSID: sid,
			At:             at,
			CloseSource:    CloseSourceRoomFinished,
		})
		partCancel()
		if err != nil {
			log.Printf("tracking.error level=error step=close_participant_room_finished room_id=%s room_sid=%s sid=%s err=%q", in.RoomID, in.RoomSID, sid, err)
			failures = append(failures, fmt.Errorf("participant %s: %w", sid, err))
		}
	}
	if err := errors.Join(failures...); err != nil {
		return err
	}
	closeCtx, closeCancel := stepCtx(batchCtx)
	defer closeCancel()
	if err := s.repo.CloseRoomSession(closeCtx, in.RoomSID, at, CloseReasonRoomFinished); err != nil {
		log.Printf("tracking.error level=error step=close_room_session room_id=%s room_sid=%s err=%q", in.RoomID, in.RoomSID, err)
		return err
	}
	return nil
}

func (s *Service) RecordRoomGone(ctx context.Context, in RoomGoneInput) error {
	if in.RoomID == uuid.Nil && in.RoomSID == "" {
		return nil
	}

	batchCtx, cancel := batchDetachedCtx(ctx)
	defer cancel()

	at := normalizedTime(in.At, s.now)
	listCtx, listCancel := stepCtx(batchCtx)
	openSIDs, err := s.listOpenParticipationSIDs(listCtx, in)
	listCancel()
	if err != nil {
		log.Printf("tracking.error level=error step=list_open_room_gone room_id=%s room_sid=%s err=%q", in.RoomID, in.RoomSID, err)
		return err
	}
	var failures []error
	closed := 0
	for _, sid := range openSIDs {
		partCtx, partCancel := stepCtx(batchCtx)
		err := s.recordParticipantLeft(partCtx, ParticipantLeftInput{
			RoomSID:        in.RoomSID,
			RoomID:         in.RoomID,
			ParticipantSID: sid,
			At:             at,
			CloseSource:    CloseSourceRoomGone,
		})
		partCancel()
		if err != nil {
			log.Printf("tracking.error level=error step=close_participant_room_gone room_id=%s room_sid=%s sid=%s err=%q", in.RoomID, in.RoomSID, sid, err)
			failures = append(failures, fmt.Errorf("participant %s: %w", sid, err))
			continue
		}
		closed++
	}
	if closed > 0 {
		log.Printf("tracking.gap_closed level=warn source=room_gone room_id=%s room_sid=%s tracking_gap_closed=%d", in.RoomID, in.RoomSID, closed)
	}
	if err := errors.Join(failures...); err != nil {
		return err
	}
	closeCtx, closeCancel := stepCtx(batchCtx)
	defer closeCancel()
	if err := s.closeRoomSessionsForGone(closeCtx, in, at); err != nil {
		log.Printf("tracking.error level=error step=close_room_gone room_id=%s room_sid=%s err=%q", in.RoomID, in.RoomSID, err)
		return err
	}
	return nil
}

func (s *Service) listOpenParticipationSIDs(ctx context.Context, in RoomGoneInput) ([]string, error) {
	if in.RoomSID != "" {
		return s.repo.ListOpenParticipationSIDsByRoomSID(ctx, in.RoomSID)
	}
	return s.repo.ListOpenParticipationSIDsByRoomID(ctx, in.RoomID)
}

func (s *Service) closeRoomSessionsForGone(ctx context.Context, in RoomGoneInput, at time.Time) error {
	if in.RoomSID != "" {
		return s.repo.CloseRoomSession(ctx, in.RoomSID, at, CloseReasonRoomGone)
	}
	return s.repo.CloseOpenRoomSessionsByRoomID(ctx, in.RoomID, at, CloseReasonRoomGone)
}

func (s *Service) ReconcileRoom(ctx context.Context, in ReconcileRoomInput) (int, error) {
	if in.RoomSID == "" || in.RoomID == uuid.Nil {
		return 0, nil
	}

	batchCtx, cancel := batchDetachedCtx(ctx)
	defer cancel()

	at := normalizedTime(in.At, s.now)
	activeSIDs := make(map[string]struct{}, len(in.Participants))
	peak := int32(len(in.Participants))
	var failures []error
	for _, p := range in.Participants {
		activeSIDs[p.SID] = struct{}{}
		joinCtx, joinCancel := stepCtx(batchCtx)
		err := s.recordParticipantJoined(joinCtx, ParticipantJoinedInput{
			RoomSID:          in.RoomSID,
			RoomID:           in.RoomID,
			ParticipantSID:   p.SID,
			UserID:           p.UserID,
			At:               at,
			RoomCreatedAt:    in.RoomCreatedAt,
			PeakParticipants: peak,
			OpenSource:       OpenSourceHydrate,
		})
		joinCancel()
		if err != nil {
			log.Printf("tracking.error level=error step=reconcile_join room_id=%s room_sid=%s sid=%s err=%q", in.RoomID, in.RoomSID, p.SID, err)
			failures = append(failures, fmt.Errorf("join %s: %w", p.SID, err))
		}
	}

	listCtx, listCancel := stepCtx(batchCtx)
	openSIDs, err := s.repo.ListOpenParticipationSIDsByRoomSID(listCtx, in.RoomSID)
	listCancel()
	if err != nil {
		log.Printf("tracking.error level=error step=reconcile_list_open room_id=%s room_sid=%s err=%q", in.RoomID, in.RoomSID, err)
		return 0, errors.Join(append(failures, err)...)
	}

	closed := 0
	for _, sid := range openSIDs {
		if _, alive := activeSIDs[sid]; alive {
			continue
		}
		leaveCtx, leaveCancel := stepCtx(batchCtx)
		err := s.recordParticipantLeft(leaveCtx, ParticipantLeftInput{
			RoomSID:        in.RoomSID,
			RoomID:         in.RoomID,
			ParticipantSID: sid,
			At:             at,
			CloseSource:    CloseSourceHydrate,
		})
		leaveCancel()
		if err != nil {
			log.Printf("tracking.error level=error step=reconcile_leave room_id=%s room_sid=%s sid=%s err=%q", in.RoomID, in.RoomSID, sid, err)
			failures = append(failures, fmt.Errorf("leave %s: %w", sid, err))
			continue
		}
		closed++
	}
	if closed > 0 {
		log.Printf("tracking.gap_closed level=warn source=hydrate room_id=%s room_sid=%s tracking_gap_closed=%d", in.RoomID, in.RoomSID, closed)
	}
	return closed, errors.Join(failures...)
}

func (s *Service) RecordTrackState(ctx context.Context, in TrackStateInput) error {
	if in.ParticipantSID == "" || in.UserID == uuid.Nil {
		return nil
	}
	field, startedMetric, secondsMetric, ok := trackMetrics(in.Kind)
	if !ok {
		return nil
	}

	opCtx, cancel := detachedCtx(ctx)
	defer cancel()

	at := normalizedTime(in.At, s.now)
	if in.Active {
		set, err := s.states.StartState(opCtx, in.ParticipantSID, field, at)
		if err != nil || !set {
			return err
		}
		return s.repo.UpsertActivityAdd(opCtx, ActivityDelta{
			DayUTC: utcDate(at),
			UserID: in.UserID,
			RoomID: in.RoomID,
			Metric: startedMetric,
			Value:  1,
		})
	}

	startedAt, existed, err := s.states.PopState(opCtx, in.ParticipantSID, field)
	if err != nil || !existed {
		return err
	}
	deltas := durationForField(field, elapsedSeconds(&startedAt, at))
	updated, err := s.repo.AccumulateDurations(opCtx, DurationUpdate{LiveKitParticipantSID: in.ParticipantSID, Durations: deltas})
	if err != nil {
		restoreCtx, restoreCancel := detachedCtx(context.Background())
		restoreErr := s.states.RestoreState(restoreCtx, in.ParticipantSID, field, startedAt)
		restoreCancel()
		if restoreErr != nil {
			log.Printf("tracking.error level=error step=restore_state event_type=track_state metric=%s room_id=%s sid=%s err=%q", secondsMetric, in.RoomID, in.ParticipantSID, restoreErr)
		}
		log.Printf("tracking.error level=error step=accumulate_durations event_type=track_state metric=%s room_id=%s sid=%s err=%q", secondsMetric, in.RoomID, in.ParticipantSID, err)
		return err
	}
	if updated {
		s.recordActivitySpan(opCtx, in.RoomID, in.UserID, secondsMetric, startedAt, at)
	}
	return nil
}

func (s *Service) RecordAwayEntered(ctx context.Context, in AwayEnteredInput) error {
	if in.UserID == uuid.Nil || in.ParticipantSID == "" {
		return nil
	}

	opCtx, cancel := detachedCtx(ctx)
	defer cancel()

	at := normalizedTime(in.At, s.now)
	prevRoomID := in.PrevRoomID
	if prevRoomID == uuid.Nil {
		prevRoomID = in.RoomID
	}
	prevSID, hadPrev, err := s.states.SwapAwayParticipant(opCtx, in.UserID, in.ParticipantSID)
	if err != nil {
		return err
	}
	if hadPrev && prevSID != in.ParticipantSID {
		if err := s.closeAwayField(opCtx, prevRoomID, in.UserID, prevSID, at); err != nil {
			log.Printf("tracking.error level=warn step=close_prev_away room_id=%s prev_sid=%s sid=%s err=%q", prevRoomID, prevSID, in.ParticipantSID, err)
		}
	}
	set, err := s.states.StartState(opCtx, in.ParticipantSID, FieldAwayStartedAt, at)
	if err != nil || !set {
		return err
	}
	return s.repo.UpsertActivityAdd(opCtx, ActivityDelta{
		DayUTC: utcDate(at),
		UserID: in.UserID,
		RoomID: in.RoomID,
		Metric: MetricAwayEntered,
		Value:  1,
	})
}

func (s *Service) RecordAwayEnded(ctx context.Context, in AwayEndedInput) error {
	if in.UserID == uuid.Nil {
		return nil
	}

	opCtx, cancel := detachedCtx(ctx)
	defer cancel()

	sid, ok, err := s.states.PopAwayParticipant(opCtx, in.UserID)
	if err != nil || !ok {
		return err
	}
	at := normalizedTime(in.At, s.now)
	if err := s.closeAwayField(opCtx, in.RoomID, in.UserID, sid, at); err != nil {
		s.restoreAwayParticipant(in.RoomID, in.UserID, sid)
		return err
	}
	return nil
}

func (s *Service) closeAwayField(ctx context.Context, roomID, userID uuid.UUID, sid string, at time.Time) error {
	startedAt, existed, err := s.states.PopState(ctx, sid, FieldAwayStartedAt)
	if err != nil || !existed {
		return err
	}
	deltas := DurationDeltas{AwaySeconds: elapsedSeconds(&startedAt, at)}
	updated, err := s.repo.AccumulateDurations(ctx, DurationUpdate{LiveKitParticipantSID: sid, Durations: deltas})
	if err != nil {
		restoreCtx, restoreCancel := detachedCtx(context.Background())
		restoreErr := s.states.RestoreState(restoreCtx, sid, FieldAwayStartedAt, startedAt)
		restoreCancel()
		if restoreErr != nil {
			log.Printf("tracking.error level=error step=restore_state event_type=away_ended metric=%s room_id=%s sid=%s err=%q", MetricAwaySeconds, roomID, sid, restoreErr)
		}
		log.Printf("tracking.error level=error step=accumulate_durations event_type=away_ended metric=%s room_id=%s sid=%s err=%q", MetricAwaySeconds, roomID, sid, err)
		return err
	}
	if updated {
		s.recordActivitySpan(ctx, roomID, userID, MetricAwaySeconds, startedAt, at)
	}
	return nil
}

func (s *Service) restoreAwayParticipant(roomID, userID uuid.UUID, sid string) {
	restoreCtx, restoreCancel := detachedCtx(context.Background())
	defer restoreCancel()
	if restoreErr := s.states.RestoreAwayParticipant(restoreCtx, userID, sid); restoreErr != nil {
		log.Printf("tracking.error level=error step=restore_away_sid event_type=away_ended room_id=%s sid=%s err=%q", roomID, sid, restoreErr)
	}
}

func (s *Service) UpdateTimezone(ctx context.Context, userID uuid.UUID, raw string) (string, error) {
	tz, err := timezone.Validate(raw)
	if err != nil {
		return "", ErrInvalidTimezone()
	}

	opCtx, cancel := context.WithTimeout(ctx, trackingTimeout)
	defer cancel()

	if err := s.repo.UpdateUserTimezone(opCtx, userID, tz); err != nil {
		return "", ErrUpdateTimezone(err)
	}
	return tz, nil
}

func (s *Service) RecordAppOpen(ctx context.Context, userID uuid.UUID, platform string) (AppOpenResponse, error) {
	metric, ok := appOpenMetric(platform)
	if !ok {
		return AppOpenResponse{}, ErrInvalidPlatform()
	}

	opCtx, cancel := context.WithTimeout(ctx, trackingTimeout)
	defer cancel()

	dayUTC := utcDate(s.now())
	if err := s.repo.UpsertActivityAppOpen(opCtx, dayUTC, userID, metric); err != nil {
		return AppOpenResponse{}, ErrRecordActivity(err)
	}
	return AppOpenResponse{
		Recorded: true,
		Metric:   metric,
		DayUTC:   dayUTC.Format("2006-01-02"),
	}, nil
}

func (s *Service) recordClosedActivityDurations(ctx context.Context, roomID, userID uuid.UUID, snap ActiveStateSnapshot, end time.Time) {
	if snap.ScreenShareStartedAt != nil {
		s.recordActivitySpan(ctx, roomID, userID, MetricScreenShareSeconds, *snap.ScreenShareStartedAt, end)
	}
	if snap.CameraStartedAt != nil {
		s.recordActivitySpan(ctx, roomID, userID, MetricCameraSeconds, *snap.CameraStartedAt, end)
	}
	if snap.AwayStartedAt != nil {
		s.recordActivitySpan(ctx, roomID, userID, MetricAwaySeconds, *snap.AwayStartedAt, end)
	}
}

func (s *Service) recordActivitySpan(ctx context.Context, roomID, userID uuid.UUID, metric string, start, end time.Time) {
	for _, part := range SplitByUTCDay(start, end) {
		if err := s.repo.UpsertActivityAdd(ctx, ActivityDelta{
			DayUTC: part.DayUTC,
			UserID: userID,
			RoomID: roomID,
			Metric: metric,
			Value:  int64(part.Seconds),
		}); err != nil {
			log.Printf("tracking.error level=warn step=activity_span metric=%s room_id=%s err=%q", metric, roomID, err)
		}
	}
}

func detachedCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), trackingTimeout)
}

func batchDetachedCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), maxBatchTrackingTimeout)
}

func stepCtx(parent context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(parent, trackingTimeout)
}

func normalizedTime(at time.Time, now func() time.Time) time.Time {
	if at.IsZero() {
		return now().UTC()
	}
	return at.UTC()
}

func roomStartTime(createdAt, fallback time.Time) time.Time {
	if createdAt.IsZero() {
		return fallback.UTC()
	}
	return createdAt.UTC()
}

func utcDate(t time.Time) time.Time {
	u := t.UTC()
	return time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
}

func normalizePlatform(p string) string {
	switch p {
	case PlatformWeb, PlatformPWA, PlatformDesktop:
		return p
	default:
		return PlatformUnknown
	}
}

func normalizeOpenSource(s string) string {
	if s == OpenSourceHydrate {
		return OpenSourceHydrate
	}
	return OpenSourceWebhook
}

func normalizeCloseSource(s string) string {
	switch s {
	case CloseSourceWebhook, CloseSourceRoomFinished, CloseSourceRoomGone, CloseSourceHydrate, CloseSourceSweep:
		return s
	default:
		return CloseSourceWebhook
	}
}

func trackMetrics(kind string) (field, startedMetric, secondsMetric string, ok bool) {
	switch kind {
	case TrackKindScreenShare:
		return FieldScreenShareStartedAt, MetricScreenShareStarted, MetricScreenShareSeconds, true
	case TrackKindCamera:
		return FieldCameraStartedAt, MetricCameraStarted, MetricCameraSeconds, true
	default:
		return "", "", "", false
	}
}

func durationForField(field string, seconds int32) DurationDeltas {
	switch field {
	case FieldScreenShareStartedAt:
		return DurationDeltas{ScreenShareSeconds: seconds}
	case FieldCameraStartedAt:
		return DurationDeltas{CameraSeconds: seconds}
	default:
		return DurationDeltas{AwaySeconds: seconds}
	}
}

func appOpenMetric(platform string) (string, bool) {
	switch platform {
	case PlatformWeb:
		return MetricAppOpenedWeb, true
	case PlatformPWA:
		return MetricAppOpenedPWA, true
	default:
		return "", false
	}
}

func maxInt32(a, b int32) int32 {
	if a > b {
		return a
	}
	return b
}
