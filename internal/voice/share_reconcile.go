package voice

import (
	"context"

	"github.com/Luzin7/vozzera-backend/internal/shared/realtime"
	"github.com/google/uuid"
	"github.com/livekit/protocol/livekit"
)

func (h *WebhookHandler) reconcileShare(ctx context.Context, roomID uuid.UUID, room *livekit.Room) error {
	revision, err := h.state.PresenceRevision(ctx, roomID)
	if err != nil {
		return err
	}
	participants, err := h.lister.ListParticipants(ctx, roomID.String())
	if err != nil {
		return err
	}
	result, err := h.state.HydrateRoom(ctx, RoomHydration{
		RoomID: roomID, Participants: withUUIDIdentity(participants),
		CreatedAt: roomCreationTime(room), ExpectedRevision: revision, PreserveEmpty: true,
	})
	if err != nil {
		return err
	}
	if result.Conflict {
		return errPresenceRevisionConflict
	}
	snapshot, err := h.state.Snapshot(ctx, roomID)
	if err != nil {
		return err
	}
	h.events.publishPresence(ctx, roomID, realtime.PresenceSnapshot, snapshot.Participants)
	return nil
}
