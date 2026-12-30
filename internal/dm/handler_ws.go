package dm

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"time"

	"github.com/Luzin7/vozzera-backend/internal/shared/realtime"
	"github.com/Luzin7/vozzera-backend/internal/transport/ws"
	"github.com/google/uuid"
)

const (
	wsMessageTimeout  = 5 * time.Second
	typingAuthTimeout = 2 * time.Second
)

type WSDeps struct {
	Repo      Repository
	Sender    *SendMessageService
	Publisher realtime.Publisher
}

func RegisterWSHandlers(r *ws.Router, deps WSDeps) {
	r.Handle(CmdDMMessage, func(ctx context.Context, c *realtime.Client, data json.RawMessage) error {
		var cmd struct {
			ConversationID   uuid.UUID   `json:"conversation_id"`
			Content          string      `json:"content"`
			ReplyToMessageID *string     `json:"reply_to_message_id"`
			AttachmentIDs    []uuid.UUID `json:"attachment_ids"`
		}
		if err := json.Unmarshal(data, &cmd); err != nil {
			return nil
		}
		if cmd.ConversationID == uuid.Nil || (cmd.Content == "" && len(cmd.AttachmentIDs) == 0) {
			return nil
		}
		replyTo, err := parseReplyToID(cmd.ReplyToMessageID)
		if err != nil {
			return err
		}
		ctxMsg, cancel := context.WithTimeout(ctx, wsMessageTimeout)
		defer cancel()
		_, err = deps.Sender.Execute(ctxMsg, SendMessageInput{
			ConversationID:   cmd.ConversationID,
			UserID:           c.UserID,
			Username:         c.Username,
			Content:          cmd.Content,
			ReplyToMessageID: replyTo,
			AttachmentIDs:    cmd.AttachmentIDs,
		})
		return err
	})

	r.Handle(CmdDMTypingStart, func(ctx context.Context, c *realtime.Client, data json.RawMessage) error {
		return handleTyping(ctx, c, EventDMTypingStart, data, deps)
	})
	r.Handle(CmdDMTypingStop, func(ctx context.Context, c *realtime.Client, data json.RawMessage) error {
		return handleTyping(ctx, c, EventDMTypingStop, data, deps)
	})
}

func handleTyping(ctx context.Context, c *realtime.Client, eventType string, data json.RawMessage, deps WSDeps) error {
	var cmd struct {
		ConversationID uuid.UUID `json:"conversation_id"`
	}
	if err := json.Unmarshal(data, &cmd); err != nil || cmd.ConversationID == uuid.Nil {
		return nil
	}
	authCtx, cancel := context.WithTimeout(ctx, typingAuthTimeout)
	conv, err := requireParticipant(authCtx, deps.Repo, cmd.ConversationID, c.UserID)
	cancel()
	if err != nil {
		if !errors.Is(err, ErrConversationNotFound) {
			log.Printf("dm.typing_auth_failed level=error conversation_id=%s user_id=%s err=%q", cmd.ConversationID, c.UserID, err)
		}
		return nil
	}
	payload, err := json.Marshal(map[string]any{
		"conversation_id": conv.ID,
		"user_id":         c.UserID,
		"username":        c.Username,
	})
	if err != nil {
		return nil
	}
	return publishToPeer(ctx, deps.Publisher, conv, c.UserID, eventType, payload)
}

func parseReplyToID(raw *string) (*uuid.UUID, error) {
	if raw == nil {
		return nil, nil
	}
	id, err := uuid.Parse(*raw)
	if err != nil || id == uuid.Nil {
		return nil, ErrInvalidReplyTarget
	}
	return &id, nil
}
