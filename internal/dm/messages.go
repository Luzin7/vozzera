package dm

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Luzin7/vozzera-backend/internal/shared/messaging"
	"github.com/Luzin7/vozzera-backend/internal/shared/profile"
	"github.com/Luzin7/vozzera-backend/internal/shared/realtime"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

type ReplyToPayload struct {
	ID       uuid.UUID `json:"id"`
	Username string    `json:"username"`
	Content  string    `json:"content"`
}

type MessagePayload struct {
	ID             uuid.UUID                     `json:"id"`
	ConversationID uuid.UUID                     `json:"conversation_id"`
	UserID         uuid.UUID                     `json:"user_id"`
	Username       string                        `json:"username"`
	DisplayName    string                        `json:"display_name"`
	AvatarURL      string                        `json:"avatar_url"`
	Content        string                        `json:"content"`
	CreatedAt      time.Time                     `json:"created_at"`
	ReplyTo        *ReplyToPayload               `json:"reply_to"`
	Reactions      []ReactionSummary             `json:"reactions"`
	Attachments    []messaging.AttachmentPayload `json:"attachments"`
}

type MessageUpdatedPayload struct {
	ContentID      uuid.UUID `json:"content_id"`
	ConversationID uuid.UUID `json:"conversation_id"`
	UserID         uuid.UUID `json:"user_id"`
	Content        string    `json:"content"`
}

type MessageDeletedPayload struct {
	ContentID      uuid.UUID `json:"content_id"`
	ConversationID uuid.UUID `json:"conversation_id"`
	UserID         uuid.UUID `json:"user_id"`
}

type SendMessageInput struct {
	ConversationID   uuid.UUID
	UserID           uuid.UUID
	Username         string
	Content          string
	ReplyToMessageID *uuid.UUID
	AttachmentIDs    []uuid.UUID
}

type SendMessageOption func(*SendMessageService)

func WithTransactor(tx Transactor) SendMessageOption {
	return func(s *SendMessageService) {
		s.transactor = tx
	}
}

type SendMessageService struct {
	repo          Repository
	publisher     realtime.Publisher
	transactor    Transactor
	signer        messaging.AttachmentSigner
	attachmentTTL time.Duration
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

func (s *SendMessageService) ConfigureAttachments(tx Transactor, signer messaging.AttachmentSigner, ttl time.Duration) {
	if tx != nil {
		s.transactor = tx
	}
	s.signer = signer
	s.attachmentTTL = ttl
}

func (s *SendMessageService) Execute(ctx context.Context, in SendMessageInput) (CreateDMMessageRow, error) {
	content := strings.TrimSpace(in.Content)
	if (content == "" && len(in.AttachmentIDs) == 0) || utf8.RuneCountInString(content) > messaging.MaxMessageLength {
		return CreateDMMessageRow{}, ErrInvalidContent
	}
	if err := messaging.ValidateAttachmentIDs(in.AttachmentIDs); err != nil {
		return CreateDMMessageRow{}, ErrAttachmentInvalid
	}

	conv, err := requireParticipant(ctx, s.repo, in.ConversationID, in.UserID)
	if err != nil {
		return CreateDMMessageRow{}, err
	}

	author, err := s.repo.GetDMAuthorProfile(ctx, in.UserID)
	if err != nil {
		return CreateDMMessageRow{}, ErrCreateMessage(err)
	}

	replyTo, err := s.resolveReplyTo(ctx, in)
	if err != nil {
		return CreateDMMessageRow{}, err
	}

	replyID, replyUsername, replyContent := replyToColumns(replyTo)
	var msg CreateDMMessageRow
	attachments := []messaging.AttachmentPayload{}
	create := func(repo Repository) error {
		var txErr error
		msg, txErr = repo.CreateDMMessage(ctx, CreateDMMessageParams{
			DmConversationID: in.ConversationID,
			UserID:           in.UserID,
			Content:          content,
			ReplyToMessageID: replyID,
			ReplyToUsername:  replyUsername,
			ReplyToContent:   replyContent,
		})
		if txErr != nil {
			return ErrCreateMessage(txErr)
		}
		if txErr = repo.TouchConversationLastMessage(ctx, TouchConversationLastMessageParams{ID: in.ConversationID, At: msg.CreatedAt}); txErr != nil {
			return ErrCreateMessage(txErr)
		}
		attachments, txErr = claimDMAttachments(ctx, repo, s.signer, s.attachmentTTL, msg.ID, in.UserID, in.AttachmentIDs)
		return txErr
	}
	if err := s.persist(ctx, in.AttachmentIDs, create); err != nil {
		return CreateDMMessageRow{}, err
	}

	payloadBytes, err := json.Marshal(MessagePayload{
		ID:             msg.ID,
		ConversationID: msg.DmConversationID,
		UserID:         in.UserID,
		Username:       in.Username,
		DisplayName:    author.DisplayName,
		AvatarURL:      profile.AvatarURL(in.UserID, author.AvatarKey, author.AvatarVersion),
		Content:        msg.Content,
		CreatedAt:      msg.CreatedAt,
		ReplyTo:        replyTo,
		Reactions:      []ReactionSummary{},
		Attachments:    attachments,
	})
	if err != nil {
		log.Printf("dm.marshal_failed level=error conversation_id=%s err=%q", msg.DmConversationID, err)
		return msg, nil
	}
	publishToParticipants(ctx, s.publisher, conv, EventDMMessageCreated, payloadBytes)
	return msg, nil
}

func (s *SendMessageService) resolveReplyTo(ctx context.Context, in SendMessageInput) (*ReplyToPayload, error) {
	if in.ReplyToMessageID == nil {
		return nil, nil
	}
	target, err := s.repo.GetDMReplyTarget(ctx, GetDMReplyTargetParams{
		ID:               *in.ReplyToMessageID,
		DmConversationID: in.ConversationID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrInvalidReplyTarget
	}
	if err != nil {
		return nil, ErrGetReplyTarget(err)
	}
	return &ReplyToPayload{ID: target.ID, Username: target.Username, Content: target.Content}, nil
}

func (s *SendMessageService) persist(ctx context.Context, ids []uuid.UUID, create func(Repository) error) error {
	if len(ids) > 0 && s.transactor == nil {
		return ErrAttachmentInvalid
	}
	if s.transactor == nil {
		return create(s.repo)
	}
	return s.transactor.WithinTx(ctx, TxLimits{LockTimeout: 2 * time.Second, StatementTimeout: 5 * time.Second}, create)
}

func replyToColumns(replyTo *ReplyToPayload) (pgtype.UUID, pgtype.Text, pgtype.Text) {
	if replyTo == nil {
		return pgtype.UUID{}, pgtype.Text{}, pgtype.Text{}
	}
	return pgtype.UUID{Bytes: replyTo.ID, Valid: true},
		pgtype.Text{String: replyTo.Username, Valid: true},
		pgtype.Text{String: replyTo.Content, Valid: true}
}

func claimDMAttachments(ctx context.Context, repo Repository, signer messaging.AttachmentSigner, ttl time.Duration, msgID, ownerID uuid.UUID, ids []uuid.UUID) ([]messaging.AttachmentPayload, error) {
	result := make([]messaging.AttachmentPayload, 0, len(ids))
	if len(ids) == 0 {
		return result, nil
	}
	attRepo, ok := repo.(AttachmentRepository)
	if !ok || signer == nil {
		return nil, ErrAttachmentInvalid
	}
	for _, id := range ids {
		row, err := attRepo.ClaimDMAttachment(ctx, ClaimDMAttachmentParams{
			DmMessageID: pgtype.UUID{Bytes: msgID, Valid: true},
			ID:          id,
			OwnerID:     ownerID,
		})
		if err != nil {
			return nil, ErrAttachmentInvalid
		}
		signed, err := signer.PresignGet(ctx, row.ObjectKey, ttl)
		if err != nil {
			return nil, err
		}
		result = append(result, messaging.AttachmentPayload{
			ID:           row.ID,
			ContentType:  row.ContentType,
			SizeBytes:    row.SizeBytes,
			URL:          signed.URL,
			URLExpiresAt: signed.ExpiresAt,
		})
	}
	return result, nil
}

type GetMessagesInput struct {
	ConversationID uuid.UUID
	UserID         uuid.UUID
	Limit          int
	Before         string
}

type GetMessagesOutput struct {
	Messages    []GetDMMessagesRow
	Reactions   map[uuid.UUID][]ReactionSummary
	NextBefore  string
	Attachments map[uuid.UUID][]messaging.AttachmentPayload
}

type GetMessagesService struct {
	repo   Repository
	signer messaging.AttachmentSigner
	ttl    time.Duration
}

func NewGetMessagesService(repo Repository) *GetMessagesService {
	return &GetMessagesService{repo: repo}
}

func (s *GetMessagesService) ConfigureAttachments(signer messaging.AttachmentSigner, ttl time.Duration) {
	s.signer = signer
	s.ttl = ttl
}

func (s *GetMessagesService) Execute(ctx context.Context, in GetMessagesInput) (GetMessagesOutput, error) {
	if _, err := requireParticipant(ctx, s.repo, in.ConversationID, in.UserID); err != nil {
		return GetMessagesOutput{}, err
	}
	limit := messaging.ClampMessagesLimit(in.Limit)

	var before *messaging.Cursor
	if in.Before != "" {
		cursor, err := messaging.DecodeCursor(in.Before)
		if err != nil {
			return GetMessagesOutput{}, ErrInvalidCursor
		}
		before = &cursor
	}

	messages, err := s.fetchPage(ctx, in.ConversationID, before, limit+1)
	if err != nil {
		return GetMessagesOutput{}, ErrGetMessages(err)
	}

	hasMore := len(messages) > limit
	if hasMore {
		messages = messages[:limit]
	}
	nextBefore := ""
	if hasMore {
		oldest := messages[len(messages)-1]
		nextBefore = messaging.Cursor{CreatedAt: oldest.CreatedAt, ID: oldest.ID}.Encode()
	}
	slices.Reverse(messages)
	if messages == nil {
		messages = []GetDMMessagesRow{}
	}

	reactions, err := s.fetchReactions(ctx, messages)
	if err != nil {
		return GetMessagesOutput{}, ErrGetMessages(err)
	}
	attachments, err := s.fetchAttachments(ctx, messages)
	if err != nil {
		return GetMessagesOutput{}, ErrGetMessages(err)
	}
	return GetMessagesOutput{Messages: messages, Reactions: reactions, NextBefore: nextBefore, Attachments: attachments}, nil
}

func (s *GetMessagesService) fetchPage(ctx context.Context, convID uuid.UUID, before *messaging.Cursor, limit int) ([]GetDMMessagesRow, error) {
	if before == nil {
		return s.repo.GetDMMessages(ctx, GetDMMessagesParams{DmConversationID: convID, Limit: int32(limit)})
	}
	rows, err := s.repo.GetDMMessagesBefore(ctx, GetDMMessagesBeforeParams{
		DmConversationID: convID,
		BeforeCreatedAt:  before.CreatedAt,
		BeforeID:         before.ID,
		Limit:            int32(limit),
	})
	if err != nil {
		return nil, err
	}
	result := make([]GetDMMessagesRow, 0, len(rows))
	for _, row := range rows {
		result = append(result, GetDMMessagesRow(row))
	}
	return result, nil
}

func (s *GetMessagesService) fetchReactions(ctx context.Context, messages []GetDMMessagesRow) (map[uuid.UUID][]ReactionSummary, error) {
	reactions := make(map[uuid.UUID][]ReactionSummary, len(messages))
	if len(messages) == 0 {
		return reactions, nil
	}
	ids := make([]uuid.UUID, 0, len(messages))
	for _, m := range messages {
		ids = append(ids, m.ID)
	}
	rows, err := s.repo.GetDMReactionsByMessageIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		reactions[row.MessageID] = append(reactions[row.MessageID], ReactionSummary{
			Emoji:   row.Emoji,
			Count:   row.Count,
			UserIDs: row.UserIds,
		})
	}
	return reactions, nil
}

func (s *GetMessagesService) fetchAttachments(ctx context.Context, messages []GetDMMessagesRow) (map[uuid.UUID][]messaging.AttachmentPayload, error) {
	result := map[uuid.UUID][]messaging.AttachmentPayload{}
	if s.signer == nil || len(messages) == 0 {
		return result, nil
	}
	attRepo, ok := s.repo.(AttachmentRepository)
	if !ok {
		return nil, ErrAttachmentInvalid
	}
	ids := make([]uuid.UUID, 0, len(messages))
	for _, m := range messages {
		ids = append(ids, m.ID)
	}
	rows, err := attRepo.GetDMMessageAttachments(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		signed, err := s.signer.PresignGet(ctx, row.ObjectKey, s.ttl)
		if err != nil {
			return nil, err
		}
		msgID := uuid.UUID(row.DmMessageID.Bytes)
		result[msgID] = append(result[msgID], messaging.AttachmentPayload{
			ID:           row.ID,
			ContentType:  row.ContentType,
			SizeBytes:    row.SizeBytes,
			URL:          signed.URL,
			URLExpiresAt: signed.ExpiresAt,
		})
	}
	return result, nil
}

type UpdateMessageInput struct {
	ConversationID uuid.UUID
	ContentID      uuid.UUID
	UserID         uuid.UUID
	Content        string
}

type UpdateMessageService struct {
	repo      Repository
	publisher realtime.Publisher
}

func NewUpdateMessageService(repo Repository, publisher realtime.Publisher) *UpdateMessageService {
	return &UpdateMessageService{repo: repo, publisher: publisher}
}

func (s *UpdateMessageService) Execute(ctx context.Context, in UpdateMessageInput) (UpdateDMMessageRow, error) {
	content := strings.TrimSpace(in.Content)
	if content == "" || utf8.RuneCountInString(content) > messaging.MaxMessageLength {
		return UpdateDMMessageRow{}, ErrInvalidContent
	}
	conv, err := requireParticipant(ctx, s.repo, in.ConversationID, in.UserID)
	if err != nil {
		return UpdateDMMessageRow{}, err
	}

	msg, err := s.repo.UpdateDMMessage(ctx, UpdateDMMessageParams{
		Content:          content,
		ID:               in.ContentID,
		UserID:           in.UserID,
		DmConversationID: in.ConversationID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return UpdateDMMessageRow{}, ErrMessageNotEditable
	}
	if err != nil {
		return UpdateDMMessageRow{}, ErrUpdateMessage(err)
	}

	payload, err := json.Marshal(MessageUpdatedPayload{
		ContentID:      msg.ID,
		ConversationID: msg.DmConversationID,
		UserID:         in.UserID,
		Content:        msg.Content,
	})
	if err != nil {
		log.Printf("dm.marshal_failed level=error type=%s conversation_id=%s err=%q", EventDMMessageUpdated, msg.DmConversationID, err)
		return msg, nil
	}
	publishToParticipants(ctx, s.publisher, conv, EventDMMessageUpdated, payload)
	return msg, nil
}

type DeleteMessageInput struct {
	ConversationID uuid.UUID
	ContentID      uuid.UUID
	UserID         uuid.UUID
}

type DeleteMessageService struct {
	repo      Repository
	publisher realtime.Publisher
	cleaner   AttachmentCleaner
}

func NewDeleteMessageService(repo Repository, publisher realtime.Publisher) *DeleteMessageService {
	return &DeleteMessageService{repo: repo, publisher: publisher}
}

func (s *DeleteMessageService) ConfigureCleaner(cleaner AttachmentCleaner) {
	s.cleaner = cleaner
}

func (s *DeleteMessageService) Execute(ctx context.Context, in DeleteMessageInput) (DeleteDMMessageRow, error) {
	conv, err := requireParticipant(ctx, s.repo, in.ConversationID, in.UserID)
	if err != nil {
		return DeleteDMMessageRow{}, err
	}

	msg, err := s.repo.DeleteDMMessage(ctx, DeleteDMMessageParams{
		ID:               in.ContentID,
		DmConversationID: in.ConversationID,
		UserID:           in.UserID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return DeleteDMMessageRow{}, ErrMessageNotDeletable
	}
	if err != nil {
		return DeleteDMMessageRow{}, ErrDeleteMessage(err)
	}

	if s.cleaner != nil {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		if cleanErr := s.cleaner.DeleteForDMMessage(cleanupCtx, msg.ID); cleanErr != nil {
			log.Printf("dm.attachment_delete_failed level=error message_id=%s err=%q", msg.ID, cleanErr)
		}
		cancel()
	}

	payload, err := json.Marshal(MessageDeletedPayload{
		ContentID:      msg.ID,
		ConversationID: msg.DmConversationID,
		UserID:         in.UserID,
	})
	if err != nil {
		log.Printf("dm.marshal_failed level=error type=%s conversation_id=%s err=%q", EventDMMessageDeleted, msg.DmConversationID, err)
		return msg, nil
	}
	publishToParticipants(ctx, s.publisher, conv, EventDMMessageDeleted, payload)
	return msg, nil
}
