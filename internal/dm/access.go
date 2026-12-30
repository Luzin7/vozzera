package dm

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type Access struct {
	repo Repository
}

func NewAccess(repo Repository) *Access {
	return &Access{repo: repo}
}

func (a *Access) CanAccess(ctx context.Context, conversationID, userID uuid.UUID) (bool, error) {
	_, err := a.repo.GetConversationForParticipant(ctx, GetConversationForParticipantParams{
		ID:     conversationID,
		UserID: userID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}
