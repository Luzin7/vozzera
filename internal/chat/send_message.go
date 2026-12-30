package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/Luzin7/vozzera-backend/internal/shared/profile"
	"github.com/Luzin7/vozzera-backend/internal/shared/realtime"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

type SendMessageInput struct {
	RoomID           uuid.UUID
	UserID           uuid.UUID
	Username         string
	Content          string
	ReplyToMessageID *uuid.UUID
	AttachmentIDs    []uuid.UUID
}

type SendMessageOutput struct {
	ID        uuid.UUID
	RoomID    uuid.UUID
	UserID    uuid.UUID
	Username  string
	Content   string
	CreatedAt time.Time
	ReplyTo   *ReplyToPayload
}
type SendMessageOption func(*SendMessageService)

func WithPushNotifier(notifier PushNotifier) SendMessageOption {
	return func(s *SendMessageService) {
		s.notifier = notifier
	}
}

type SendMessageService struct {
	repo          Repository
	publisher     realtime.Publisher
	transactor    Transactor
	signer        AttachmentSigner
	attachmentTTL time.Duration
	notifier      PushNotifier
}

func NewSendMessageService(repo Repository, publisher realtime.Publisher, opts ...SendMessageOption) *SendMessageService {
	s := &SendMessageService{repo: repo, publisher: publisher}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s
}

func (s *SendMessageService) ConfigureAttachments(tx Transactor, signer AttachmentSigner, ttl time.Duration) {
	s.transactor = tx
	s.signer = signer
	s.attachmentTTL = ttl
}

func (s *SendMessageService) Execute(ctx context.Context, in SendMessageInput) (SendMessageOutput, error) {
	content := strings.TrimSpace(in.Content)
	if (content == "" && len(in.AttachmentIDs) == 0) || len(content) > 4000 {
		return SendMessageOutput{}, ErrInvalidContent
	}

	if err := validateAttachmentIDs(in.AttachmentIDs); err != nil {
		return SendMessageOutput{}, err
	}

	author, err := s.authorProfile(ctx, in.UserID)
	if err != nil {
		return SendMessageOutput{}, err
	}

	replyTo, err := s.resolveReplyTo(ctx, in)
	if err != nil {
		return SendMessageOutput{}, err
	}

	replyToID, replyToUsername, replyToContent := replyToColumns(replyTo)
	var msg CreateMessageRow
	attachments := []AttachmentPayload{}
	create := func(repo Repository) error {
		var err error
		msg, err = repo.CreateMessage(ctx, CreateMessageParams{RoomID: in.RoomID, UserID: in.UserID, Content: pgtype.Text{String: content, Valid: true}, ReplyToMessageID: replyToID, ReplyToUsername: replyToUsername, ReplyToContent: replyToContent})
		if err != nil {
			return ErrCreateMessage(err)
		}
		attachments, err = claimAttachments(ctx, repo, s.signer, s.attachmentTTL, msg.ID, in.UserID, in.AttachmentIDs)
		return err
	}
	err = s.persistMessage(ctx, in.AttachmentIDs, create)
	if err != nil {
		return SendMessageOutput{}, err
	}

	payload := MessagePayload{
		ID:          msg.ID,
		RoomID:      msg.RoomID,
		UserID:      in.UserID,
		Username:    in.Username,
		DisplayName: author.DisplayName,
		AvatarURL:   profile.AvatarURL(in.UserID, author.AvatarKey, author.AvatarVersion),
		Content:     msg.Content.String,
		CreatedAt:   msg.CreatedAt.Time,
		ReplyTo:     replyTo,
		Reactions:   []ReactionSummary{},
		Attachments: attachments,
	}

	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		log.Printf("Erro ao serializar payload: %v", err)
	}

	topic := realtime.Topic(fmt.Sprintf("room:%s", msg.RoomID.String()))

	env := realtime.Envelope{
		V:     1,
		Type:  EventMessageCreated,
		Topic: topic,
		TS:    time.Now(),
		Data:  payloadBytes,
	}

	err = s.publisher.Publish(ctx, topic, env)
	if err != nil {
		log.Printf("Erro ao publicar mensagem: %v", err)
	}
	if s.notifier != nil {
		s.notifier.NotifyMessage(MessagePushEvent{
			RoomID:   msg.RoomID,
			SenderID: in.UserID,
			Username: in.Username,
			Content:  msg.Content.String,
		})
	}

	return SendMessageOutput{
		ID:        msg.ID,
		RoomID:    msg.RoomID,
		UserID:    in.UserID,
		Username:  in.Username,
		Content:   msg.Content.String,
		CreatedAt: msg.CreatedAt.Time,
		ReplyTo:   replyTo,
	}, nil
}

func (s *SendMessageService) resolveReplyTo(ctx context.Context, in SendMessageInput) (*ReplyToPayload, error) {
	if in.ReplyToMessageID == nil {
		return nil, nil
	}

	target, err := s.repo.GetReplyTarget(ctx, GetReplyTargetParams{
		ID:     *in.ReplyToMessageID,
		RoomID: in.RoomID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrInvalidReplyTarget
	}
	if err != nil {
		return nil, ErrGetReplyTarget(err)
	}

	return &ReplyToPayload{
		ID:       target.ID,
		Username: target.Username,
		Content:  target.Content.String,
	}, nil
}

func replyToColumns(replyTo *ReplyToPayload) (pgtype.UUID, pgtype.Text, pgtype.Text) {
	if replyTo == nil {
		return pgtype.UUID{}, pgtype.Text{}, pgtype.Text{}
	}
	return pgtype.UUID{Bytes: replyTo.ID, Valid: true},
		pgtype.Text{String: replyTo.Username, Valid: true},
		pgtype.Text{String: replyTo.Content, Valid: true}
}

func (s *SendMessageService) persistMessage(ctx context.Context, ids []uuid.UUID, create func(Repository) error) error {
	if len(ids) == 0 {
		return create(s.repo)
	}
	if s.transactor == nil {
		return ErrAttachmentInvalid
	}
	return s.transactor.WithinTx(ctx, TxLimits{LockTimeout: 2 * time.Second, StatementTimeout: 5 * time.Second}, create)
}

type AuthorProfileReader interface {
	GetMessageAuthorProfile(context.Context, uuid.UUID) (GetMessageAuthorProfileRow, error)
}

func (s *SendMessageService) authorProfile(ctx context.Context, userID uuid.UUID) (GetMessageAuthorProfileRow, error) {
	reader, ok := s.repo.(AuthorProfileReader)
	if !ok {
		return GetMessageAuthorProfileRow{}, nil
	}
	return reader.GetMessageAuthorProfile(ctx, userID)
}
