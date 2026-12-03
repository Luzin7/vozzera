package auth

import (
	"context"
	"errors"
	"net/http"

	"github.com/Luzin7/vozzera-backend/internal/shared/httpx"
	sharedprofile "github.com/Luzin7/vozzera-backend/internal/shared/profile"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type ProfileReader interface {
	GetPublicProfile(context.Context, uuid.UUID) (GetPublicProfileRow, error)
}

type ProfileReadHandler struct {
	repo ProfileReader
}

func NewProfileReadHandler(repo ProfileReader) *ProfileReadHandler {
	return &ProfileReadHandler{repo: repo}
}

func (h *ProfileReadHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	profile, err := h.repo.GetPublicProfile(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "Não foi possível carregar o perfil", http.StatusInternalServerError)
		return
	}
	avatarURL := sharedprofile.AvatarURL(id, profile.AvatarKey, profile.AvatarVersion)
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, http.StatusOK, struct {
		ID          uuid.UUID `json:"id"`
		Username    string    `json:"username"`
		DisplayName string    `json:"display_name"`
		Bio         string    `json:"bio"`
		StatusText  string    `json:"status_text"`
		AvatarURL   string    `json:"avatar_url"`
	}{ID: profile.ID, Username: profile.Username, DisplayName: profile.DisplayName, Bio: profile.Bio, StatusText: profile.StatusText, AvatarURL: avatarURL})
}
