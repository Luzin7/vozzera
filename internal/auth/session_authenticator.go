package auth

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type SessionAuthenticator struct {
	repo        Repository
	touchWindow time.Duration
	ttl         time.Duration
}

type UserClaims struct {
	ID        uuid.UUID
	UserID    uuid.UUID
	ExpiresAt time.Time
	Role      string
	Username  string
	Refreshed bool
}

func NewSessionAuthenticator(repo Repository, touchWindow, ttl time.Duration) *SessionAuthenticator {
	return &SessionAuthenticator{repo: repo, touchWindow: touchWindow, ttl: ttl}
}

func (a *SessionAuthenticator) AuthenticateSession(ctx context.Context, sessionID string) (UserClaims, error) {
	sid, err := uuid.Parse(sessionID)
	if err != nil {
		return UserClaims{}, ErrSessionInvalid(ErrInvalidSessionID())
	}

	session, err := a.repo.GetSessionByID(ctx, sid)
	if errors.Is(err, pgx.ErrNoRows) {
		return UserClaims{}, ErrSessionInvalid(nil)
	}
	if err != nil {
		return UserClaims{}, err
	}

	if time.Now().After(session.ExpiresAt) {
		return UserClaims{}, ErrSessionInvalid(ErrSessionExpired())
	}

	expiresAt, refreshed, err := a.refreshExpiryIfNeeded(ctx, session)
	if err != nil {
		return UserClaims{}, err
	}

	return UserClaims{
		ID:        session.ID,
		UserID:    session.UserID,
		ExpiresAt: expiresAt,
		Role:      session.Role,
		Username:  session.Username,
		Refreshed: refreshed,
	}, nil
}

func (a *SessionAuthenticator) refreshExpiryIfNeeded(ctx context.Context, session GetSessionByIDRow) (time.Time, bool, error) {
	if time.Until(session.ExpiresAt) >= a.touchWindow {
		return session.ExpiresAt, false, nil
	}

	newExpiresAt := time.Now().Add(a.ttl)
	rows, err := a.repo.TouchSession(ctx, TouchSessionParams{
		ID:        session.ID,
		ExpiresAt: newExpiresAt,
	})
	if err != nil {
		return time.Time{}, false, err
	}
	if rows == 0 {
		return session.ExpiresAt, false, nil
	}
	return newExpiresAt, true, nil
}
