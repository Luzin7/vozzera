package voice

import (
	"context"
	"log"
	"net/http"
	"time"

	"github.com/Luzin7/vozzera-backend/internal/shared/realtime"
	"github.com/google/uuid"
	"github.com/livekit/protocol/auth"
	"github.com/livekit/protocol/livekit"
	"github.com/livekit/protocol/webhook"
)

const maxWebhookBodyBytes = 1 << 16 // 64 KB

type WebhookOption func(*WebhookHandler)

func WithPushNotifier(notifier PushNotifier) WebhookOption {
	return func(h *WebhookHandler) {
		h.notifier = notifier
	}
}

type WebhookHandler struct {
	keyProvider auth.KeyProvider
	state       VoiceRoomState
	publisher   realtime.Publisher
	events      *awayEvents
	leaves      *RecentLeaves
	lister      RoomLister
	tracker     Tracker
	notifier    PushNotifier
}

func NewWebhookHandler(apiKey, apiSecret string, state VoiceRoomState, publisher realtime.Publisher, leaves *RecentLeaves, tracker Tracker, opts ...WebhookOption) *WebhookHandler {
	if leaves == nil {
		leaves = NewRecentLeaves()
	}
	h := &WebhookHandler{
		keyProvider: auth.NewSimpleKeyProvider(apiKey, apiSecret),
		state:       state,
		publisher:   publisher,
		events:      newAwayEvents(state, publisher),
		leaves:      leaves,
		tracker:     tracker,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(h)
		}
	}
	return h
}

func participantFromEvent(p *livekit.ParticipantInfo) Participant {
	participant := Participant{
		SID:      p.GetSid(),
		UserID:   p.GetIdentity(),
		Username: p.GetName(),
	}
	for _, track := range p.GetTracks() {
		if track.GetSource() == livekit.TrackSource_SCREEN_SHARE {
			participant.Streaming = true
			break
		}
	}
	return participant
}

func (h *WebhookHandler) Handle(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxWebhookBodyBytes)

	receivedAt := time.Now()
	event, err := webhook.ReceiveWebhookEvent(r, h.keyProvider)
	if err != nil {
		http.Error(w, "failed to receive webhook event: "+err.Error(), http.StatusBadRequest)
		return
	}

	logWebhookDropped(log.Default(), event)

	roomID, err := uuid.Parse(event.Room.GetName())
	if err != nil {
		w.WriteHeader(http.StatusOK)
		return
	}

	if err := h.dispatch(r.Context(), roomID, event); err != nil {
		log.Printf("voice.webhook level=error event_id=%s event=%s room_id=%s status=503 err=%q", event.GetId(), event.GetEvent(), roomID, err)
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}

	logWebhookPublished(log.Default(), roomID.String(), event, receivedAt, time.Now())
	w.WriteHeader(http.StatusOK)
}

func logMissingRoomCreationTime(event *livekit.WebhookEvent, roomID uuid.UUID) {
	if !roomCreationTime(event.GetRoom()).IsZero() {
		return
	}
	log.Printf("voice.session level=warn cause=missing_room_creation_time event_id=%s event=%s room_id=%s", event.GetId(), event.GetEvent(), roomID)
}

func (h *WebhookHandler) dispatch(ctx context.Context, roomID uuid.UUID, event *livekit.WebhookEvent) error {
	roomSID := event.GetRoom().GetSid()
	switch event.Event {
	case webhook.EventParticipantJoined:
		logMissingRoomCreationTime(event, roomID)
		return h.handleJoined(ctx, roomID, roomSID, event)
	case webhook.EventParticipantLeft:
		logMissingRoomCreationTime(event, roomID)
		return h.handleLeft(ctx, roomID, roomSID, event)
	case webhook.EventRoomFinished:
		return h.handleFinished(ctx, roomID, roomSID, event)
	case webhook.EventTrackPublished, webhook.EventTrackUnpublished:
		return h.handleTrackEvent(ctx, roomID, roomSID, event)
	default:
		return nil
	}
}

func (h *WebhookHandler) handleTrackEvent(ctx context.Context, roomID uuid.UUID, roomSID string, event *livekit.WebhookEvent) error {
	source := event.GetTrack().GetSource()
	var reconcileErr error
	if source == livekit.TrackSource_SCREEN_SHARE && h.lister != nil {
		reconcileErr = h.reconcileShare(ctx, roomID, event.GetRoom())
	}
	h.trackMediaChange(ctx, roomID, roomSID, event, source)
	return reconcileErr
}

func (h *WebhookHandler) trackMediaChange(ctx context.Context, roomID uuid.UUID, roomSID string, event *livekit.WebhookEvent, source livekit.TrackSource) {
	kind := ""
	switch source {
	case livekit.TrackSource_SCREEN_SHARE:
		kind = TrackKindScreenShare
	case livekit.TrackSource_CAMERA:
		kind = TrackKindCamera
	default:
		return
	}
	p := participantFromEvent(event.GetParticipant())
	userID, ok := parseTrackingUserID(event.GetEvent(), roomID.String(), roomSID, p.SID, p.UserID)
	if !ok {
		return
	}
	err := h.tracker.OnTrackState(ctx, TrackMediaEvent{
		ParticipantSID: p.SID,
		RoomID:         roomID,
		UserID:         userID,
		Kind:           kind,
		Active:         event.GetEvent() == webhook.EventTrackPublished,
		At:             unixMillis(event.GetCreatedAt()),
	})
	logTrackingFailure("track_state", roomID, roomSID, err)
}

func (h *WebhookHandler) handleJoined(ctx context.Context, roomID uuid.UUID, roomSID string, event *livekit.WebhookEvent) error {
	p := participantFromEvent(event.Participant)
	at := unixMillis(event.GetCreatedAt())
	roomCreatedAt := roomCreationTime(event.GetRoom())

	result, err := h.state.Join(ctx, JoinInput{RoomID: roomID, Participant: p, At: at, RoomCreatedAt: roomCreatedAt})
	if err != nil {
		return err
	}

	h.events.publishPresence(ctx, roomID, realtime.PresenceJoined, result.Participants)
	h.events.publishSession(ctx, roomID, result.SessionStartedAt)
	if result.ClearedAway != nil {
		logAwayCleared(*result.ClearedAway, "joined")
		_ = h.events.publishCurrentAwayList(ctx, roomID)
		h.events.publishEnded(ctx, result.ClearedAway.RoomID, result.ClearedAway.UserID, AwayEndedReturned)
	}
	if result.IsNew && h.notifier != nil {
		if userID, parseErr := uuid.Parse(p.UserID); parseErr == nil {
			h.notifier.NotifyVoiceJoin(VoiceJoinPushEvent{
				RoomID:   roomID,
				UserID:   userID,
				Username: p.Username,
			})
		}
	}
	h.trackParticipantJoined(ctx, roomID, roomSID, p, at, roomCreatedAt, int32(len(result.Participants)))
	if result.ClearedAway != nil {
		h.trackAwayEnded(ctx, result.ClearedAway.RoomID, result.ClearedAway.UserID, at)
	}
	return nil
}

func (h *WebhookHandler) handleLeft(ctx context.Context, roomID uuid.UUID, roomSID string, event *livekit.WebhookEvent) error {
	logSessionEnded(log.Default(), roomID.String(), event)

	p := participantFromEvent(event.Participant)
	at := unixMillis(event.GetCreatedAt())

	result, err := h.state.Leave(ctx, LeaveInput{RoomID: roomID, SID: p.SID, At: at, RoomCreatedAt: roomCreationTime(event.GetRoom())})
	if err != nil {
		return err
	}

	if !result.Left && h.leaves.Consume(p.SID) {
		h.trackParticipantLeft(ctx, roomID, roomSID, p, at)
		return nil
	}

	h.events.publishPresence(ctx, roomID, realtime.PresenceLeft, result.Participants)
	h.events.publishSession(ctx, roomID, result.SessionStartedAt)
	if result.Emptied {
		h.events.publishAwayList(ctx, roomID, nil)
	}
	h.announceRemovedAwayEnded(ctx, roomID, result.RemovedAway, "room_empty")
	h.trackParticipantLeft(ctx, roomID, roomSID, p, at)
	return nil
}

func (h *WebhookHandler) handleFinished(ctx context.Context, roomID uuid.UUID, roomSID string, event *livekit.WebhookEvent) error {
	removed, err := h.state.Finish(ctx, roomID)
	if err != nil {
		return err
	}

	h.events.publishPresence(ctx, roomID, realtime.PresenceSnapshot, nil)
	h.events.publishSession(ctx, roomID, nil)
	h.events.publishAwayList(ctx, roomID, nil)
	h.announceRemovedAwayEnded(ctx, roomID, removed, "room_finished")
	trackErr := h.tracker.OnRoomFinished(ctx, TrackFinishedEvent{
		RoomSID: roomSID,
		RoomID:  roomID,
		At:      unixMillis(event.GetCreatedAt()),
	})
	logTrackingFailure("room_finished", roomID, roomSID, trackErr)
	return nil
}

func (h *WebhookHandler) trackParticipantJoined(ctx context.Context, roomID uuid.UUID, roomSID string, p Participant, at, roomCreatedAt time.Time, peak int32) {
	userID, ok := parseTrackingUserID(webhook.EventParticipantJoined, roomID.String(), roomSID, p.SID, p.UserID)
	if !ok {
		return
	}
	err := h.tracker.OnParticipantJoined(ctx, TrackJoinedEvent{
		RoomSID:          roomSID,
		RoomID:           roomID,
		ParticipantSID:   p.SID,
		UserID:           userID,
		At:               at,
		RoomCreatedAt:    roomCreatedAt,
		PeakParticipants: peak,
	})
	logTrackingFailure("participant_joined", roomID, roomSID, err)
}

func (h *WebhookHandler) trackParticipantLeft(ctx context.Context, roomID uuid.UUID, roomSID string, p Participant, at time.Time) {
	if _, ok := parseTrackingUserID(webhook.EventParticipantLeft, roomID.String(), roomSID, p.SID, p.UserID); !ok {
		return
	}
	err := h.tracker.OnParticipantLeft(ctx, TrackLeftEvent{
		RoomSID:        roomSID,
		RoomID:         roomID,
		ParticipantSID: p.SID,
		At:             at,
	})
	logTrackingFailure("participant_left", roomID, roomSID, err)
}

func (h *WebhookHandler) trackAwayEnded(ctx context.Context, roomID, userID uuid.UUID, at time.Time) {
	err := h.tracker.OnAwayEnded(ctx, TrackAwayEndedEvent{RoomID: roomID, UserID: userID, At: at})
	logTrackingFailure("away_ended", roomID, "", err)
}

func (h *WebhookHandler) announceRemovedAwayEnded(ctx context.Context, roomID uuid.UUID, removed []AwayEntry, cause string) {
	for _, entry := range removed {
		logAwayCleared(entry, cause)
		h.events.publishEnded(ctx, roomID, entry.UserID, AwayEndedRoomEmpty)
	}
}

func unixMillis(seconds int64) time.Time {
	if seconds <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(seconds * 1000)
}
