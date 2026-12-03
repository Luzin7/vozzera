package chat

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"time"

	"github.com/Luzin7/vozzera-backend/internal/shared/realtime"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type DeleteMessageInput struct {
	RoomID    uuid.UUID
	ContentID uuid.UUID
	UserID    uuid.UUID
	IsMod     bool
}

type DeleteMessageOutput struct {
	Message DeleteMessageRow
}

type DeleteMessageService struct {
	repo      Repository
	publisher realtime.Publisher
	cleaner   AttachmentCleaner
}

func NewDeleteMessageService(repo Repository, publisher realtime.Publisher) *DeleteMessageService {
	return &DeleteMessageService{repo: repo, publisher: publisher}
}

type AttachmentCleaner interface {
	DeleteForMessage(context.Context, uuid.UUID) error
}

func (s *DeleteMessageService) ConfigureCleaner(cleaner AttachmentCleaner) { s.cleaner = cleaner }

func (s *DeleteMessageService) Execute(ctx context.Context, in DeleteMessageInput) (DeleteMessageOutput, error) {
	msg, err := s.repo.DeleteMessage(ctx, DeleteMessageParams{
		ID:     in.ContentID,
		UserID: in.UserID,
		RoomID: in.RoomID,
		IsMod:  in.IsMod,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return DeleteMessageOutput{}, ErrMessageNotDeletable
	}
	if err != nil {
		return DeleteMessageOutput{}, ErrDeleteMessage(err)
	}

	if s.cleaner != nil {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		if cleanupErr := s.cleaner.DeleteForMessage(cleanupCtx, msg.ID); cleanupErr != nil {
			log.Printf("upload.message_cleanup_failed message=%s err=%q", msg.ID, cleanupErr)
		}
		cancel()
	}

	payload := MessageDeletedPayload{
		ContentID: msg.ID,
		RoomID:    msg.RoomID,
		UserID:    msg.UserID,
		IsMod:     in.IsMod,
	}
	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return DeleteMessageOutput{}, ErrDeleteMessage(err)
	}

	topic := realtime.RoomTopic(msg.RoomID)

	err = s.publisher.Publish(ctx, topic, realtime.Envelope{
		V:     1,
		Type:  EventMessageDeleted,
		Topic: topic,
		TS:    time.Now(),
		Data:  payloadBytes,
	})
	if err != nil {
		return DeleteMessageOutput{}, ErrDeleteMessage(err)
	}

	return DeleteMessageOutput{Message: msg}, nil
}
