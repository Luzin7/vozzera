package tracking

import (
	"context"
	"time"

	"github.com/google/uuid"
)

type RoomSessionUpsert struct {
	LiveKitRoomSID   string
	RoomID           *uuid.UUID
	DMConversationID *uuid.UUID
	StartedAt        time.Time
	PeakParticipants int32
}

type ParticipationInsert struct {
	LiveKitParticipantSID string
	LiveKitRoomSID        string
	RoomID                *uuid.UUID
	DMConversationID      *uuid.UUID
	UserID                uuid.UUID
	JoinedAt              time.Time
	ClientPlatform        string
	OpenSource            string
}

type CloseParticipationParams struct {
	LiveKitParticipantSID string
	LeftAt                time.Time
	Durations             DurationDeltas
	CloseSource           string
}

type CloseParticipationResult struct {
	Closed        bool
	LiveKitRoomID string
	UserID        uuid.UUID
	JoinedAt      time.Time
	LeftAt        time.Time
}

type DurationUpdate struct {
	LiveKitParticipantSID string
	Durations             DurationDeltas
}

type ActivityDelta struct {
	DayUTC time.Time
	UserID uuid.UUID
	RoomID uuid.UUID
	Metric string
	Value  int64
}

type Repository interface {
	UpsertRoomAndParticipation(ctx context.Context, room RoomSessionUpsert, part ParticipationInsert) error
	CloseParticipationAndRecordCopresence(ctx context.Context, params CloseParticipationParams) (CloseParticipationResult, error)
	AccumulateDurations(ctx context.Context, update DurationUpdate) (bool, error)
	ListOpenParticipationSIDsByRoomSID(ctx context.Context, roomSID string) ([]string, error)
	ListOpenParticipationSIDsByRoomID(ctx context.Context, roomID uuid.UUID) ([]string, error)
	CloseRoomSession(ctx context.Context, roomSID string, endedAt time.Time, reason string) error
	CloseOpenRoomSessionsByRoomID(ctx context.Context, roomID uuid.UUID, endedAt time.Time, reason string) error
	UpsertActivityAdd(ctx context.Context, delta ActivityDelta) error
	UpsertActivityAppOpen(ctx context.Context, dayUTC time.Time, userID uuid.UUID, metric string) error
	UpdateUserTimezone(ctx context.Context, userID uuid.UUID, tz string) error
}
