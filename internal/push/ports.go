package push

import (
	"context"
	"net/netip"

	"github.com/google/uuid"
)

type Repository interface {
	UpsertPushSubscription(ctx context.Context, arg UpsertPushSubscriptionParams) error
	DeletePushSubscriptionByOwner(ctx context.Context, arg DeletePushSubscriptionByOwnerParams) error
	DeletePushSubscriptionByEndpoint(ctx context.Context, endpoint string) error
	PrunePushSubscription(ctx context.Context, endpoint string) (int64, error)
	ListPushTargetsForRoom(ctx context.Context, arg ListPushTargetsForRoomParams) ([]ListPushTargetsForRoomRow, error)
	RecordPushFailure(ctx context.Context, endpoint string) (int32, error)
	ResetPushFailure(ctx context.Context, endpoint string) error
}

type PushClient interface {
	Send(ctx context.Context, target Target, payload []byte) (int, error)
}

type RoomInfo struct {
	Name      string
	StaffOnly bool
	HasVoice  bool
}

type RoomInfoReader interface {
	GetRoomInfo(ctx context.Context, roomID uuid.UUID) (RoomInfo, error)
}

type VoiceParticipantsReader interface {
	ActiveUserIDs(ctx context.Context, roomID uuid.UUID) ([]uuid.UUID, error)
}

type Resolver func(ctx context.Context, host string) ([]netip.Addr, error)
