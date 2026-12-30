package dm

import (
	"context"
	"time"

	"github.com/google/uuid"
)

type Repository interface {
	UserExists(ctx context.Context, id uuid.UUID) (bool, error)
	GetOrCreateConversation(ctx context.Context, arg GetOrCreateConversationParams) (DmConversation, error)
	GetConversationForParticipant(ctx context.Context, arg GetConversationForParticipantParams) (DmConversation, error)
	GetConversationSummaryForUser(ctx context.Context, arg GetConversationSummaryForUserParams) (GetConversationSummaryForUserRow, error)
	ListConversationsForUser(ctx context.Context, userID uuid.UUID) ([]ListConversationsForUserRow, error)
	CreateDMMessage(ctx context.Context, arg CreateDMMessageParams) (CreateDMMessageRow, error)
	TouchConversationLastMessage(ctx context.Context, arg TouchConversationLastMessageParams) error
	GetDMReplyTarget(ctx context.Context, arg GetDMReplyTargetParams) (GetDMReplyTargetRow, error)
	GetDMMessages(ctx context.Context, arg GetDMMessagesParams) ([]GetDMMessagesRow, error)
	GetDMMessagesBefore(ctx context.Context, arg GetDMMessagesBeforeParams) ([]GetDMMessagesBeforeRow, error)
	UpdateDMMessage(ctx context.Context, arg UpdateDMMessageParams) (UpdateDMMessageRow, error)
	DeleteDMMessage(ctx context.Context, arg DeleteDMMessageParams) (DeleteDMMessageRow, error)
	LockDMMessage(ctx context.Context, arg LockDMMessageParams) (uuid.UUID, error)
	GetDMReactionState(ctx context.Context, arg GetDMReactionStateParams) (GetDMReactionStateRow, error)
	AddDMReaction(ctx context.Context, arg AddDMReactionParams) (int64, error)
	RemoveDMReaction(ctx context.Context, arg RemoveDMReactionParams) (int64, error)
	GetDMReactionsByMessageIDs(ctx context.Context, messageIDs []uuid.UUID) ([]GetDMReactionsByMessageIDsRow, error)
	GetDMAuthorProfile(ctx context.Context, id uuid.UUID) (GetDMAuthorProfileRow, error)
}

type AttachmentRepository interface {
	ClaimDMAttachment(ctx context.Context, arg ClaimDMAttachmentParams) (ClaimDMAttachmentRow, error)
	GetDMMessageAttachments(ctx context.Context, messageIDs []uuid.UUID) ([]GetDMMessageAttachmentsRow, error)
}

type AttachmentCleaner interface {
	DeleteForDMMessage(ctx context.Context, messageID uuid.UUID) error
}

type Transactor interface {
	WithinTx(ctx context.Context, limits TxLimits, fn func(Repository) error) error
}

type TxLimits struct {
	LockTimeout      time.Duration
	StatementTimeout time.Duration
}
