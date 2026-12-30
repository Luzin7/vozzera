package dm

import (
	"bytes"
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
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

func (s *ConversationService) Open(ctx context.Context, callerID, peerID uuid.UUID) (GetConversationSummaryForUserRow, error) {
	if peerID == uuid.Nil || callerID == peerID {
		return GetConversationSummaryForUserRow{}, ErrSelfDM
	}

	exists, err := s.repo.UserExists(ctx, peerID)
	if err != nil {
		return GetConversationSummaryForUserRow{}, ErrConversationOp(err)
	}
	if !exists {
		return GetConversationSummaryForUserRow{}, ErrPeerNotFound
	}

	userA, userB := CanonicalPair(callerID, peerID)
	conv, err := s.repo.GetOrCreateConversation(ctx, GetOrCreateConversationParams{
		UserAID: userA,
		UserBID: userB,
	})
	if err != nil {
		return GetConversationSummaryForUserRow{}, ErrConversationOp(err)
	}

	summary, err := s.repo.GetConversationSummaryForUser(ctx, GetConversationSummaryForUserParams{
		UserID: callerID,
		ID:     conv.ID,
	})
	if err != nil {
		return GetConversationSummaryForUserRow{}, ErrConversationOp(err)
	}
	return summary, nil
}

func (s *ConversationService) List(ctx context.Context, callerID uuid.UUID) ([]ListConversationsForUserRow, error) {
	rows, err := s.repo.ListConversationsForUser(ctx, callerID)
	if err != nil {
		return nil, ErrConversationOp(err)
	}
	if rows == nil {
		return []ListConversationsForUserRow{}, nil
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
