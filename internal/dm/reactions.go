package dm

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"time"

	"github.com/Luzin7/vozzera-backend/internal/shared/messaging"
	"github.com/Luzin7/vozzera-backend/internal/shared/realtime"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const (
	reactionLockTimeout      = 2 * time.Second
	reactionStatementTimeout = 5 * time.Second
)

type ReactionSummary struct {
	Emoji   string      `json:"emoji"`
	Count   int32       `json:"count"`
	UserIDs []uuid.UUID `json:"user_ids"`
}

type ReactionPayload struct {
	ConversationID uuid.UUID `json:"conversation_id"`
	MessageID      uuid.UUID `json:"message_id"`
	Emoji          string    `json:"emoji"`
	UserID         uuid.UUID `json:"user_id"`
	Username       string    `json:"username"`
	Count          int32     `json:"count"`
}

type ReactionInput struct {
	ConversationID uuid.UUID
	MessageID      uuid.UUID
	UserID         uuid.UUID
	Username       string
	Emoji          string
}

func normalizeDMEmoji(raw string) (string, error) {
	emoji, err := messaging.NormalizeEmoji(raw)
	if errors.Is(err, messaging.ErrEmptyEmoji) {
		return "", ErrEmptyEmoji
	}
	if errors.Is(err, messaging.ErrEmojiTooLong) {
		return "", ErrEmojiTooLong
	}
	return emoji, nil
}

func summarizeReaction(ctx context.Context, repo Repository, messageID uuid.UUID, emoji string) (ReactionSummary, error) {
	rows, err := repo.GetDMReactionsByMessageIDs(ctx, []uuid.UUID{messageID})
	if err != nil {
		return ReactionSummary{}, err
	}
	for _, row := range rows {
		if row.Emoji != emoji {
			continue
		}
		return ReactionSummary{Emoji: row.Emoji, Count: row.Count, UserIDs: row.UserIds}, nil
	}
	return ReactionSummary{Emoji: emoji, UserIDs: []uuid.UUID{}}, nil
}

type AddReactionService struct {
	repo       Repository
	publisher  realtime.Publisher
	transactor Transactor
}

func NewAddReactionService(repo Repository, publisher realtime.Publisher, transactor Transactor) *AddReactionService {
	return &AddReactionService{repo: repo, publisher: publisher, transactor: transactor}
}

func (s *AddReactionService) Execute(ctx context.Context, in ReactionInput) (ReactionSummary, error) {
	emoji, err := normalizeDMEmoji(in.Emoji)
	if err != nil {
		return ReactionSummary{}, err
	}
	in.Emoji = emoji

	conv, err := requireParticipant(ctx, s.repo, in.ConversationID, in.UserID)
	if err != nil {
		return ReactionSummary{}, err
	}

	txCtx, cancel := context.WithTimeout(ctx, reactionStatementTimeout)
	defer cancel()

	var inserted int64
	var reaction ReactionSummary
	err = s.transactor.WithinTx(txCtx, TxLimits{LockTimeout: reactionLockTimeout, StatementTimeout: reactionStatementTimeout}, func(repo Repository) error {
		state, stateErr := reactionStateForUpdate(txCtx, repo, in)
		if stateErr != nil {
			return stateErr
		}
		if !state.EmojiExists && state.DistinctEmojiCount >= messaging.MaxDistinctEmojis {
			return ErrTooManyReactions
		}
		inserted, stateErr = repo.AddDMReaction(txCtx, AddDMReactionParams{
			MessageID: in.MessageID,
			UserID:    in.UserID,
			Emoji:     emoji,
		})
		if stateErr != nil {
			return ErrAddReaction(stateErr)
		}
		reaction, stateErr = summarizeReaction(txCtx, repo, in.MessageID, emoji)
		if stateErr != nil {
			return ErrAddReaction(stateErr)
		}
		return nil
	})
	if err != nil {
		return ReactionSummary{}, err
	}
	if inserted == 0 {
		return reaction, nil
	}
	publishReaction(ctx, s.publisher, conv, EventDMReactionAdded, in, reaction.Count)
	return reaction, nil
}

func reactionStateForUpdate(ctx context.Context, repo Repository, in ReactionInput) (GetDMReactionStateRow, error) {
	if _, err := repo.LockDMMessage(ctx, LockDMMessageParams{MessageID: in.MessageID, ConversationID: in.ConversationID}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return GetDMReactionStateRow{}, ErrMessageNotFound
		}
		return GetDMReactionStateRow{}, ErrAddReaction(err)
	}
	state, err := repo.GetDMReactionState(ctx, GetDMReactionStateParams{
		ReactionEmoji:  in.Emoji,
		MessageID:      in.MessageID,
		ConversationID: in.ConversationID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return GetDMReactionStateRow{}, ErrMessageNotFound
	}
	if err != nil {
		return GetDMReactionStateRow{}, ErrAddReaction(err)
	}
	return state, nil
}

type RemoveReactionService struct {
	repo      Repository
	publisher realtime.Publisher
}

func NewRemoveReactionService(repo Repository, publisher realtime.Publisher) *RemoveReactionService {
	return &RemoveReactionService{repo: repo, publisher: publisher}
}

func (s *RemoveReactionService) Execute(ctx context.Context, in ReactionInput) (ReactionSummary, error) {
	emoji, err := normalizeDMEmoji(in.Emoji)
	if err != nil {
		return ReactionSummary{}, err
	}
	in.Emoji = emoji

	conv, err := requireParticipant(ctx, s.repo, in.ConversationID, in.UserID)
	if err != nil {
		return ReactionSummary{}, err
	}

	_, err = s.repo.GetDMReactionState(ctx, GetDMReactionStateParams{
		ReactionEmoji:  emoji,
		MessageID:      in.MessageID,
		ConversationID: in.ConversationID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return ReactionSummary{}, ErrMessageNotFound
	}
	if err != nil {
		return ReactionSummary{}, ErrRemoveReaction(err)
	}

	removed, err := s.repo.RemoveDMReaction(ctx, RemoveDMReactionParams{
		MessageID: in.MessageID,
		UserID:    in.UserID,
		Emoji:     emoji,
	})
	if err != nil {
		return ReactionSummary{}, ErrRemoveReaction(err)
	}
	reaction, err := summarizeReaction(ctx, s.repo, in.MessageID, emoji)
	if err != nil {
		return ReactionSummary{}, ErrRemoveReaction(err)
	}
	if removed == 0 {
		return reaction, nil
	}
	publishReaction(ctx, s.publisher, conv, EventDMReactionRemoved, in, reaction.Count)
	return reaction, nil
}

func publishReaction(ctx context.Context, publisher realtime.Publisher, conv DmConversation, eventType string, in ReactionInput, count int32) {
	payload, err := json.Marshal(ReactionPayload{
		ConversationID: in.ConversationID,
		MessageID:      in.MessageID,
		Emoji:          in.Emoji,
		UserID:         in.UserID,
		Username:       in.Username,
		Count:          count,
	})
	if err != nil {
		log.Printf("dm.marshal_failed level=error type=%s conversation_id=%s err=%q", eventType, in.ConversationID, err)
		return
	}
	publishToParticipants(ctx, publisher, conv, eventType, payload)
}
