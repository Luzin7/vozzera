package auth

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
)

type ProfileWriter interface {
	UpdateProfile(context.Context, UpdateProfileParams) (UpdateProfileRow, error)
	DisplayNameMatchesOtherUsername(context.Context, DisplayNameMatchesOtherUsernameParams) (bool, error)
}

type UpdateProfileInput struct {
	UserID      uuid.UUID
	DisplayName *string
	Bio         *string
	StatusText  *string
}

type UpdateProfileService struct {
	repo ProfileWriter
}

func NewUpdateProfileService(repo ProfileWriter) *UpdateProfileService {
	return &UpdateProfileService{repo: repo}
}

func optionalProfileText(value *string, trim bool) pgtype.Text {
	if value == nil {
		return pgtype.Text{}
	}
	text := *value
	if trim {
		text = strings.TrimSpace(text)
	}
	return pgtype.Text{String: text, Valid: true}
}

type UpdateProfileOutput struct {
	DisplayName   string `json:"display_name"`
	Bio           string `json:"bio"`
	StatusText    string `json:"status_text"`
	AvatarVersion int32  `json:"avatar_version"`
	Changed       bool   `json:"-"`
}

func (s *UpdateProfileService) Execute(ctx context.Context, in UpdateProfileInput) (UpdateProfileOutput, error) {
	if in.DisplayName == nil && in.Bio == nil && in.StatusText == nil {
		return UpdateProfileOutput{}, ErrInvalidProfile()
	}
	name := optionalProfileText(in.DisplayName, true)
	bio := optionalProfileText(in.Bio, false)
	status := optionalProfileText(in.StatusText, true)
	if err := ValidateProfile(ProfileFields{DisplayName: name.String, Bio: bio.String, StatusText: status.String}); err != nil {
		return UpdateProfileOutput{}, err
	}
	if err := s.rejectOtherUsersName(ctx, in.UserID, name); err != nil {
		return UpdateProfileOutput{}, err
	}
	row, err := s.repo.UpdateProfile(ctx, UpdateProfileParams{ID: in.UserID, DisplayName: name, Bio: bio, StatusText: status})
	if err != nil {
		return UpdateProfileOutput{}, err
	}
	return UpdateProfileOutput{DisplayName: row.DisplayName, Bio: row.Bio, StatusText: row.StatusText, AvatarVersion: row.AvatarVersion, Changed: row.Changed}, nil
}

func (s *UpdateProfileService) rejectOtherUsersName(ctx context.Context, userID uuid.UUID, name pgtype.Text) error {
	if !name.Valid || name.String == "" {
		return nil
	}
	taken, err := s.repo.DisplayNameMatchesOtherUsername(ctx, DisplayNameMatchesOtherUsernameParams{DisplayName: name.String, ID: userID})
	if err != nil {
		return err
	}
	if taken {
		return ErrDisplayNameTaken()
	}
	return nil
}
