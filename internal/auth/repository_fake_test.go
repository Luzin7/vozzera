package auth

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Luzin7/vozzera-backend/internal/shared/httpx"
)

type fakeRepo struct {
	createUser                        func(context.Context, CreateUserParams) (CreateUserRow, error)
	getUserByUsername                 func(context.Context, string) (GetUserByUsernameRow, error)
	getUserByID                       func(context.Context, uuid.UUID) (User, error)
	getUserByEmail                    func(context.Context, string) (GetUserByEmailRow, error)
	getUserByIdentifier               func(context.Context, GetUserByIdentifierParams) (User, error)
	insertSession                     func(context.Context, InsertSessionParams) (InsertSessionRow, error)
	deleteSessionByID                 func(context.Context, uuid.UUID) error
	deleteSessionsByUser              func(context.Context, uuid.UUID) error
	updateUserPassword                func(context.Context, UpdateUserPasswordParams) error
	updateUserEmail                   func(context.Context, UpdateUserEmailParams) error
	insertPasswordResetToken          func(context.Context, InsertPasswordResetTokenParams) (PasswordResetToken, error)
	consumePasswordResetToken         func(context.Context, string) (uuid.UUID, error)
	cleanupExpiredPasswordResetTokens func(context.Context) error
	getSessionByID                    func(context.Context, uuid.UUID) (GetSessionByIDRow, error)
	touchSession                      func(context.Context, TouchSessionParams) (int64, error)
	updateProfile                     func(context.Context, UpdateProfileParams) (UpdateProfileRow, error)
	displayNameMatchesOtherUsername   func(context.Context, DisplayNameMatchesOtherUsernameParams) (bool, error)
}

func newFakeRepo() *fakeRepo {
	return &fakeRepo{
		createUser: func(context.Context, CreateUserParams) (CreateUserRow, error) {
			return CreateUserRow{}, errors.New("createUser não configurado")
		},
		getUserByUsername: func(context.Context, string) (GetUserByUsernameRow, error) {
			return GetUserByUsernameRow{}, errors.New("getUserByUsername não configurado")
		},
		getUserByID: func(context.Context, uuid.UUID) (User, error) {
			return User{}, errors.New("getUserByID não configurado")
		},
		getUserByEmail: func(context.Context, string) (GetUserByEmailRow, error) {
			return GetUserByEmailRow{}, errors.New("getUserByEmail não configurado")
		},
		getUserByIdentifier: func(context.Context, GetUserByIdentifierParams) (User, error) {
			return User{}, errors.New("getUserByIdentifier não configurado")
		},
		insertSession: func(context.Context, InsertSessionParams) (InsertSessionRow, error) {
			return InsertSessionRow{}, errors.New("insertSession não configurado")
		},
		deleteSessionByID: func(context.Context, uuid.UUID) error {
			return errors.New("deleteSessionByID não configurado")
		},
		deleteSessionsByUser: func(context.Context, uuid.UUID) error {
			return errors.New("deleteSessionsByUser não configurado")
		},
		updateUserPassword: func(context.Context, UpdateUserPasswordParams) error {
			return errors.New("updateUserPassword não configurado")
		},
		updateUserEmail: func(context.Context, UpdateUserEmailParams) error {
			return errors.New("updateUserEmail não configurado")
		},
		insertPasswordResetToken: func(context.Context, InsertPasswordResetTokenParams) (PasswordResetToken, error) {
			return PasswordResetToken{}, errors.New("insertPasswordResetToken não configurado")
		},
		consumePasswordResetToken: func(context.Context, string) (uuid.UUID, error) {
			return uuid.Nil, errors.New("consumePasswordResetToken não configurado")
		},
		cleanupExpiredPasswordResetTokens: func(context.Context) error {
			return errors.New("cleanupExpiredPasswordResetTokens não configurado")
		},
	}
}

func (f *fakeRepo) CreateUser(ctx context.Context, arg CreateUserParams) (CreateUserRow, error) {
	return f.createUser(ctx, arg)
}

func (f *fakeRepo) GetUserByUsername(ctx context.Context, username string) (GetUserByUsernameRow, error) {
	return f.getUserByUsername(ctx, username)
}

func (f *fakeRepo) GetUserByID(ctx context.Context, id uuid.UUID) (User, error) {
	return f.getUserByID(ctx, id)
}

func (f *fakeRepo) GetUserByEmail(ctx context.Context, email string) (GetUserByEmailRow, error) {
	return f.getUserByEmail(ctx, email)
}

func (f *fakeRepo) GetUserByIdentifier(ctx context.Context, arg GetUserByIdentifierParams) (User, error) {
	return f.getUserByIdentifier(ctx, arg)
}

func (f *fakeRepo) InsertSession(ctx context.Context, arg InsertSessionParams) (InsertSessionRow, error) {
	return f.insertSession(ctx, arg)
}

func (f *fakeRepo) DeleteSessionByID(ctx context.Context, id uuid.UUID) error {
	return f.deleteSessionByID(ctx, id)
}

func (f *fakeRepo) DeleteSessionsByUser(ctx context.Context, userID uuid.UUID) error {
	return f.deleteSessionsByUser(ctx, userID)
}

func (f *fakeRepo) UpdateUserPassword(ctx context.Context, arg UpdateUserPasswordParams) error {
	return f.updateUserPassword(ctx, arg)
}

func (f *fakeRepo) UpdateUserEmail(ctx context.Context, arg UpdateUserEmailParams) error {
	return f.updateUserEmail(ctx, arg)
}

func (f *fakeRepo) InsertPasswordResetToken(ctx context.Context, arg InsertPasswordResetTokenParams) (PasswordResetToken, error) {
	return f.insertPasswordResetToken(ctx, arg)
}

func (f *fakeRepo) ConsumePasswordResetToken(ctx context.Context, tokenHash string) (uuid.UUID, error) {
	return f.consumePasswordResetToken(ctx, tokenHash)
}

func (f *fakeRepo) CleanupExpiredPasswordResetTokens(ctx context.Context) error {
	return f.cleanupExpiredPasswordResetTokens(ctx)
}

func (f *fakeRepo) GetSessionByID(ctx context.Context, id uuid.UUID) (GetSessionByIDRow, error) {
	return f.getSessionByID(ctx, id)
}

func (f *fakeRepo) TouchSession(ctx context.Context, arg TouchSessionParams) (int64, error) {
	if f.getSessionByID == nil {
		return 0, errors.New("getSessionByID não configurado")
	}

	session, err := f.getSessionByID(ctx, arg.ID)
	if err != nil {
		return 0, err
	}

	if time.Now().After(session.ExpiresAt) {
		return 0, ErrSessionExpired()
	}

	if time.Until(arg.ExpiresAt) < 0 {
		return 0, ErrTouchSession(errors.New("nova data de expiração deve ser maior que a atual"))
	}

	if f.touchSession == nil {
		return 0, errors.New("touchSession não configurado")
	}

	return f.touchSession(ctx, arg)
}

func assertStatus(t *testing.T, err error, want int) {
	t.Helper()
	var e *httpx.Error
	if !errors.As(err, &e) {
		t.Fatalf("erro não mapeado: %v", err)
	}
	if e.Status != want {
		t.Errorf("status = %d, want %d (%s)", e.Status, want, e.Message)
	}
}

var _ Repository = (*fakeRepo)(nil)

func (f *fakeRepo) UpdateProfile(ctx context.Context, arg UpdateProfileParams) (UpdateProfileRow, error) {
	if f.updateProfile == nil {
		return UpdateProfileRow{}, errors.New("updateProfile não configurado")
	}
	return f.updateProfile(ctx, arg)
}

func (f *fakeRepo) DisplayNameMatchesOtherUsername(ctx context.Context, arg DisplayNameMatchesOtherUsernameParams) (bool, error) {
	if f.displayNameMatchesOtherUsername == nil {
		return false, nil
	}
	return f.displayNameMatchesOtherUsername(ctx, arg)
}
