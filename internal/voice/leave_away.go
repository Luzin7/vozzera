package voice

import (
	"context"
	"log"
	"time"

	"github.com/Luzin7/vozzera-backend/internal/shared/realtime"
	"github.com/google/uuid"
)

type LeaveAwayInput struct {
	UserID uuid.UUID
}

type LeaveAwayService struct {
	state   VoiceRoomState
	events  *awayEvents
	tracker Tracker
}

func NewLeaveAwayService(state VoiceRoomState, publisher realtime.Publisher, tracker Tracker) *LeaveAwayService {
	return &LeaveAwayService{state: state, events: newAwayEvents(state, publisher), tracker: tracker}
}

func (s *LeaveAwayService) Execute(ctx context.Context, in LeaveAwayInput) error {
	removed, err := s.state.LeaveAway(ctx, in.UserID)
	if err != nil {
		log.Printf("voice.away.error level=error op=leave user_id=%s room_id= err=%q", in.UserID, err)
		return ErrVoiceStateUnavailable(err)
	}
	if removed == nil {
		return nil
	}

	logAwayCleared(*removed, "returned")
	pubErr := s.events.publishCurrentAwayList(ctx, removed.RoomID)
	if pubErr == nil {
		s.events.publishEnded(ctx, removed.RoomID, removed.UserID, AwayEndedReturned)
	}
	logTrackingFailure("away_ended", removed.RoomID, "", s.tracker.OnAwayEnded(ctx, TrackAwayEndedEvent{RoomID: removed.RoomID, UserID: removed.UserID, At: time.Now().UTC()}))
	if pubErr != nil {
		return ErrVoiceStateUnavailable(pubErr)
	}
	return nil
}
