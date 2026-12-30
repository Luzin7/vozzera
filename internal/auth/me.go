package auth

import (
	"context"
	"errors"

	"github.com/Luzin7/vozzera-backend/internal/shared/profile"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type MeInput struct {
	UserID uuid.UUID
}

type MeOutput struct {
	ID          uuid.UUID
	Username    string
	Role        string
	Email       string
	DisplayName string
	Bio         string
	StatusText  string
	AvatarURL   string
	Timezone    string
}

type MeService struct {
	repo Repository
}

func NewMeService(repo Repository) *MeService {
	return &MeService{repo: repo}
}

func (s *MeService) Execute(ctx context.Context, in MeInput) (MeOutput, error) {
	user, err := s.repo.GetUserByID(ctx, in.UserID)
	if errors.Is(err, pgx.ErrNoRows) {
		return MeOutput{}, ErrUserNotFound()
	}
	if err != nil {
		return MeOutput{}, ErrGetUser(err)
	}

	avatarURL := profile.AvatarURL(user.ID, user.AvatarKey, user.AvatarVersion)
	return MeOutput{ID: user.ID, Username: user.Username, Role: user.Role, Email: user.Email, DisplayName: user.DisplayName, Bio: user.Bio, StatusText: user.StatusText, AvatarURL: avatarURL, Timezone: user.Timezone}, nil
}
