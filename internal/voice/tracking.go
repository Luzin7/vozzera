package voice

import (
	"context"
	"log"
	"time"

	"github.com/google/uuid"
)

const (
	TrackKindScreenShare = "screen_share"
	TrackKindCamera      = "camera"
)

type TrackJoinedEvent struct {
	RoomSID          string
	RoomID           uuid.UUID
	ParticipantSID   string
	UserID           uuid.UUID
	At               time.Time
	RoomCreatedAt    time.Time
	PeakParticipants int32
}

type TrackLeftEvent struct {
	RoomSID        string
	RoomID         uuid.UUID
	ParticipantSID string
	At             time.Time
}

type TrackFinishedEvent struct {
	RoomSID string
	RoomID  uuid.UUID
	At      time.Time
}

type TrackGoneEvent struct {
	RoomSID string
	RoomID  uuid.UUID
	At      time.Time
}

type TrackMediaEvent struct {
	ParticipantSID string
	RoomID         uuid.UUID
	UserID         uuid.UUID
	Kind           string
	Active         bool
	At             time.Time
}

type TrackAwayEvent struct {
	RoomID         uuid.UUID
	PrevRoomID     uuid.UUID
	UserID         uuid.UUID
	ParticipantSID string
	At             time.Time
}

type TrackAwayEndedEvent struct {
	RoomID uuid.UUID
	UserID uuid.UUID
	At     time.Time
}

type TrackActiveParticipant struct {
	SID    string
	UserID uuid.UUID
}

type TrackReconcileEvent struct {
	RoomSID       string
	RoomID        uuid.UUID
	RoomCreatedAt time.Time
	Participants  []TrackActiveParticipant
	At            time.Time
}

type Tracker interface {
	OnParticipantJoined(ctx context.Context, ev TrackJoinedEvent) error
	OnParticipantLeft(ctx context.Context, ev TrackLeftEvent) error
	OnRoomFinished(ctx context.Context, ev TrackFinishedEvent) error
	OnRoomGone(ctx context.Context, ev TrackGoneEvent) error
	OnTrackState(ctx context.Context, ev TrackMediaEvent) error
	OnAwayEntered(ctx context.Context, ev TrackAwayEvent) error
	OnAwayEnded(ctx context.Context, ev TrackAwayEndedEvent) error
	OnReconcileRoom(ctx context.Context, ev TrackReconcileEvent) error
}

func parseTrackingUserID(event, roomID, roomSID, sid, identity string) (uuid.UUID, bool) {
	userID, err := uuid.Parse(identity)
	if err != nil {
		log.Printf("voice.tracking level=warn step=parse_identity event=%s room_id=%s room_sid=%s sid=%s identity=%q err=%q", event, roomID, roomSID, sid, identity, err)
		return uuid.Nil, false
	}
	return userID, true
}

func logTrackingFailure(step string, roomID uuid.UUID, roomSID string, err error) {
	if err == nil {
		return
	}
	log.Printf("voice.tracking level=warn step=%s room_id=%s room_sid=%s err=%q", step, roomID, roomSID, err)
}

func findParticipantSID(participants []Participant, userID uuid.UUID) string {
	target := userID.String()
	for _, p := range participants {
		if p.UserID == target {
			return p.SID
		}
	}
	return ""
}
