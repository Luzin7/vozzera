package auth

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func TestAuthenticateSession_ExpiredSessionIsInvalid(t *testing.T) {
	repo := newFakeRepo()
	repo.getSessionByID = func(context.Context, uuid.UUID) (GetSessionByIDRow, error) {
		return GetSessionByIDRow{ExpiresAt: time.Now().Add(-time.Minute)}, nil
	}

	_, err := NewSessionAuthenticator(repo, time.Hour, time.Hour).AuthenticateSession(context.Background(), uuid.NewString())

	if !IsSessionInvalid(err) {
		t.Fatalf("erro = %v, want sessão inválida", err)
	}
	assertStatus(t, err, http.StatusUnauthorized)
}

func TestAuthenticateSession_MissingSessionIsInvalid(t *testing.T) {
	repo := newFakeRepo()
	repo.getSessionByID = func(context.Context, uuid.UUID) (GetSessionByIDRow, error) {
		return GetSessionByIDRow{}, pgx.ErrNoRows
	}

	_, err := NewSessionAuthenticator(repo, time.Hour, time.Hour).AuthenticateSession(context.Background(), uuid.NewString())

	if !IsSessionInvalid(err) {
		t.Fatalf("erro = %v, want sessão inválida", err)
	}
	assertStatus(t, err, http.StatusUnauthorized)
}

func TestAuthenticateSession_DatabaseErrorIsNotInvalidSession(t *testing.T) {
	repo := newFakeRepo()
	repo.getSessionByID = func(context.Context, uuid.UUID) (GetSessionByIDRow, error) {
		return GetSessionByIDRow{}, errors.New("banco indisponível")
	}

	_, err := NewSessionAuthenticator(repo, time.Hour, time.Hour).AuthenticateSession(context.Background(), uuid.NewString())

	if IsSessionInvalid(err) {
		t.Fatalf("erro = %v, não deveria ser classificada como sessão inválida", err)
	}
}

func TestAuthenticateSession_ValidSessionReturnsClaims(t *testing.T) {
	repo := newFakeRepo()
	userID := uuid.New()
	expiresAt := time.Now().Add(2 * time.Hour)
	repo.getSessionByID = func(context.Context, uuid.UUID) (GetSessionByIDRow, error) {
		return GetSessionByIDRow{
			ID:        uuid.New(),
			UserID:    userID,
			Username:  "alice",
			Role:      "user",
			ExpiresAt: expiresAt,
		}, nil
	}

	claims, err := NewSessionAuthenticator(repo, time.Hour, time.Hour).AuthenticateSession(context.Background(), uuid.NewString())

	if err != nil {
		t.Fatalf("AuthenticateSession erro: %v", err)
	}
	if claims.UserID != userID || claims.Username != "alice" || !claims.ExpiresAt.Equal(expiresAt) {
		t.Errorf("claims inesperadas: %+v", claims)
	}
	if claims.Refreshed {
		t.Error("Refreshed não deveria ser true fora da janela de renovação")
	}
}

func TestAuthenticateSession_WithinTouchWindowMarksRefreshed(t *testing.T) {
	repo := newFakeRepo()
	sessionID := uuid.New()
	oldExpiry := time.Now().Add(30 * time.Minute)
	touched := false
	repo.getSessionByID = func(context.Context, uuid.UUID) (GetSessionByIDRow, error) {
		return GetSessionByIDRow{
			ID:        sessionID,
			UserID:    uuid.New(),
			Username:  "alice",
			Role:      "user",
			ExpiresAt: oldExpiry,
		}, nil
	}
	repo.touchSession = func(context.Context, TouchSessionParams) (int64, error) {
		touched = true
		return 1, nil
	}

	claims, err := NewSessionAuthenticator(repo, time.Hour, 2*time.Hour).AuthenticateSession(context.Background(), sessionID.String())

	if err != nil {
		t.Fatalf("AuthenticateSession erro: %v", err)
	}
	if !touched || !claims.Refreshed {
		t.Fatalf("esperava TouchSession chamado e Refreshed=true, got touched=%v refreshed=%v", touched, claims.Refreshed)
	}
	if !claims.ExpiresAt.After(oldExpiry) {
		t.Errorf("ExpiresAt = %v, esperava posterior a %v", claims.ExpiresAt, oldExpiry)
	}
}

func TestAuthenticateSession_TouchSessionZeroRowsDoesNotMarkRefreshed(t *testing.T) {
	repo := newFakeRepo()
	sessionID := uuid.New()
	oldExpiry := time.Now().Add(30 * time.Minute)
	repo.getSessionByID = func(context.Context, uuid.UUID) (GetSessionByIDRow, error) {
		return GetSessionByIDRow{
			ID:        sessionID,
			UserID:    uuid.New(),
			Username:  "alice",
			Role:      "user",
			ExpiresAt: oldExpiry,
		}, nil
	}
	repo.touchSession = func(context.Context, TouchSessionParams) (int64, error) {
		return 0, nil
	}

	claims, err := NewSessionAuthenticator(repo, time.Hour, 2*time.Hour).AuthenticateSession(context.Background(), sessionID.String())

	if err != nil {
		t.Fatalf("AuthenticateSession erro: %v", err)
	}
	if claims.Refreshed {
		t.Fatal("Refreshed deveria ser false quando TouchSession afeta 0 linhas")
	}
	if !claims.ExpiresAt.Equal(oldExpiry) {
		t.Errorf("ExpiresAt = %v, want %v", claims.ExpiresAt, oldExpiry)
	}
}

func TestAuthenticateSession_TouchSessionErrorReturnsErrAndNotRefreshed(t *testing.T) {
	repo := newFakeRepo()
	sessionID := uuid.New()
	wantErr := errors.New("touch failed")
	repo.getSessionByID = func(context.Context, uuid.UUID) (GetSessionByIDRow, error) {
		return GetSessionByIDRow{
			ID:        sessionID,
			UserID:    uuid.New(),
			Username:  "alice",
			Role:      "user",
			ExpiresAt: time.Now().Add(30 * time.Minute),
		}, nil
	}
	repo.touchSession = func(context.Context, TouchSessionParams) (int64, error) {
		return 0, wantErr
	}

	claims, err := NewSessionAuthenticator(repo, time.Hour, 2*time.Hour).AuthenticateSession(context.Background(), sessionID.String())

	if !errors.Is(err, wantErr) {
		t.Fatalf("err = %v, want %v", err, wantErr)
	}
	if claims.Refreshed {
		t.Fatal("Refreshed deveria ser false quando TouchSession falha")
	}
}
