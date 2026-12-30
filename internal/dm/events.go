package dm

import (
	"context"
	"encoding/json"
	"log"
	"time"

	"github.com/Luzin7/vozzera-backend/internal/shared/realtime"
	"github.com/google/uuid"
)

const (
	CmdDMMessage     = "dm.message"
	CmdDMTypingStart = "dm.typing.start"
	CmdDMTypingStop  = "dm.typing.stop"

	EventDMMessageCreated  = "dm.message.created"
	EventDMMessageUpdated  = "dm.message.updated"
	EventDMMessageDeleted  = "dm.message.deleted"
	EventDMReactionAdded   = "dm.reaction_added"
	EventDMReactionRemoved = "dm.reaction_removed"
	EventDMTypingStart     = "dm.typing.start"
	EventDMTypingStop      = "dm.typing.stop"
)

func peerIDFor(conv DmConversation, userID uuid.UUID) uuid.UUID {
	if conv.UserAID == userID {
		return conv.UserBID
	}
	return conv.UserAID
}

func publishToParticipants(ctx context.Context, publisher realtime.Publisher, conv DmConversation, eventType string, data json.RawMessage) {
	if publisher == nil {
		return
	}
	ts := time.Now()
	for _, userID := range []uuid.UUID{conv.UserAID, conv.UserBID} {
		topic := realtime.UserTopic(userID)
		err := publisher.Publish(ctx, topic, realtime.Envelope{
			V:     1,
			Type:  eventType,
			Topic: topic,
			TS:    ts,
			Data:  data,
		})
		if err != nil {
			log.Printf("dm.publish_failed level=error type=%s conversation_id=%s user_id=%s err=%q", eventType, conv.ID, userID, err)
		}
	}
}

func publishToPeer(ctx context.Context, publisher realtime.Publisher, conv DmConversation, senderID uuid.UUID, eventType string, data json.RawMessage) error {
	if publisher == nil {
		return nil
	}
	topic := realtime.UserTopic(peerIDFor(conv, senderID))
	return publisher.Publish(ctx, topic, realtime.Envelope{
		V:     1,
		Type:  eventType,
		Topic: topic,
		TS:    time.Now(),
		Data:  data,
	})
}
