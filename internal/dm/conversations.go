package dm

import (
	"bytes"
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

func CanonicalPair(a, b uuid.UUID) (uuid.UUID, uuid.UUID) {
	if bytes.Compare(a[:], b[:]) <= 0 {
		return a, b
	}
	return b, a
}

type ConversationService struct {
	repo Repository
}

func NewConversationService(repo Repository) *ConversationService {
	return &ConversationService{repo: repo}
}

func (s *ConversationService) Open(ctx context.Context, callerID, peerID uuid.UUID) (ListConversationSummariesRow, error) {
	if peerID == uuid.Nil || callerID == peerID {
		return ListConversationSummariesRow{}, ErrSelfDM
	}

	exists, err := s.repo.UserExists(ctx, peerID)
	if err != nil {
		return ListConversationSummariesRow{}, ErrConversationOp(err)
	}
	if !exists {
		return ListConversationSummariesRow{}, ErrPeerNotFound
	}

	userA, userB := CanonicalPair(callerID, peerID)
	conv, err := s.repo.GetOrCreateConversation(ctx, GetOrCreateConversationParams{
		UserAID: userA,
		UserBID: userB,
	})
	if err != nil {
		return ListConversationSummariesRow{}, ErrConversationOp(err)
	}

	summary, err := s.summaryForConversation(ctx, callerID, conv.ID)
	if err != nil {
		return ListConversationSummariesRow{}, ErrConversationOp(err)
	}
	return summary, nil
}

func (s *ConversationService) summaryForConversation(ctx context.Context, userID, conversationID uuid.UUID) (ListConversationSummariesRow, error) {
	rows, err := s.repo.ListConversationSummaries(ctx, ListConversationSummariesParams{
		UserID:         userID,
		ConversationID: pgtype.UUID{Bytes: conversationID, Valid: true},
	})
	if err != nil {
		return ListConversationSummariesRow{}, err
	}
	if len(rows) == 0 {
		return ListConversationSummariesRow{}, pgx.ErrNoRows
	}
	return rows[0], nil
}

func (s *ConversationService) List(ctx context.Context, callerID uuid.UUID) ([]ListConversationSummariesRow, error) {
	rows, err := s.repo.ListConversationSummaries(ctx, ListConversationSummariesParams{UserID: callerID})
	if err != nil {
		return nil, ErrConversationOp(err)
	}
	if rows == nil {
		return []ListConversationSummariesRow{}, nil
	}
	return rows, nil
}

func requireParticipant(ctx context.Context, repo Repository, conversationID, userID uuid.UUID) (DmConversation, error) {
	conv, err := repo.GetConversationForParticipant(ctx, GetConversationForParticipantParams{
		ID:     conversationID,
		UserID: userID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return DmConversation{}, ErrConversationNotFound
	}
	if err != nil {
		return DmConversation{}, ErrConversationOp(err)
	}
	return conv, nil
}
