package auth

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/Luzin7/vozzera-backend/internal/shared/httpx"
	"github.com/Luzin7/vozzera-backend/internal/shared/storage"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type AvatarLimiter interface {
	Allow(context.Context, uuid.UUID) (bool, error)
}

type AvatarReader interface {
	Get(context.Context, string) (io.ReadCloser, string, error)
}

type AvatarLookup interface {
	GetUserAvatar(context.Context, uuid.UUID) (GetUserAvatarRow, error)
}

type AvatarHandler struct {
	service  *AvatarService
	reader   AvatarReader
	lookup   AvatarLookup
	limiter  AvatarLimiter
	notifier ProfileNotifier
}

func NewAvatarHandler(service *AvatarService, reader AvatarReader, lookup AvatarLookup, limiter AvatarLimiter, notifier ProfileNotifier) *AvatarHandler {
	return &AvatarHandler{service: service, reader: reader, lookup: lookup, limiter: limiter, notifier: notifier}
}

func (h *AvatarHandler) Upload(w http.ResponseWriter, r *http.Request) {
	claims, ok := httpx.UserFromContext(r.Context())
	if !ok {
		http.Error(w, "Não autenticado", http.StatusUnauthorized)
		return
	}
	if h.service == nil || h.limiter == nil {
		http.Error(w, "Envio de avatar indisponível", http.StatusServiceUnavailable)
		return
	}
	allowed, err := h.limiter.Allow(r.Context(), claims.UserID)
	if err != nil {
		http.Error(w, "Envio de avatar indisponível", http.StatusServiceUnavailable)
		return
	}
	if !allowed {
		http.Error(w, "Muitos envios. Tente novamente em instantes.", http.StatusTooManyRequests)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxAvatarBytes+64*1024)
	reader, err := r.MultipartReader()
	if err != nil {
		http.Error(w, "Arquivo inválido", http.StatusBadRequest)
		return
	}
	part, err := reader.NextPart()
	if err != nil || part.FormName() != "file" {
		http.Error(w, "Arquivo inválido", http.StatusBadRequest)
		return
	}
	defer part.Close()
	data, err := io.ReadAll(io.LimitReader(part, maxAvatarBytes+1))
	if err != nil || len(data) > maxAvatarBytes {
		http.Error(w, "Imagem excede o limite", http.StatusRequestEntityTooLarge)
		return
	}
	contentType := strings.TrimSpace(strings.Split(part.Header.Get("Content-Type"), ";")[0])
	version, err := h.service.Execute(r.Context(), AvatarInput{UserID: claims.UserID, ContentType: contentType, Data: data})
	if errors.Is(err, storage.ErrUnsupportedImage) || errors.Is(err, storage.ErrImageTooLarge) {
		http.Error(w, "Imagem inválida ou não suportada", http.StatusUnsupportedMediaType)
		return
	}
	if err != nil {
		http.Error(w, "Não foi possível atualizar a foto", http.StatusInternalServerError)
		return
	}
	notifyProfile(r.Context(), h.notifier, claims.UserID)
	httpx.WriteJSON(w, http.StatusOK, struct {
		AvatarURL string `json:"avatar_url"`
	}{AvatarURL: fmt.Sprintf("/api/users/%s/avatar?v=%d", claims.UserID, version)})
}

func (h *AvatarHandler) Read(w http.ResponseWriter, r *http.Request) {
	if h.reader == nil || h.lookup == nil {
		http.Error(w, "Imagem indisponível", http.StatusServiceUnavailable)
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	version, err := strconv.ParseInt(r.URL.Query().Get("v"), 10, 32)
	if err != nil || version < 1 {
		http.NotFound(w, r)
		return
	}
	avatar, err := h.lookup.GetUserAvatar(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (avatar.AvatarKey == "" || int64(avatar.AvatarVersion) != version)) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "Imagem indisponível", http.StatusInternalServerError)
		return
	}
	body, contentType, err := h.reader.Get(r.Context(), avatar.AvatarKey)
	if err != nil {
		http.Error(w, "Imagem indisponível", http.StatusBadGateway)
		return
	}
	defer body.Close()
	image, err := io.ReadAll(io.LimitReader(body, maxAvatarBytes+1))
	if err != nil || len(image) > maxAvatarBytes {
		http.Error(w, "Imagem indisponível", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(image)))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	_, _ = w.Write(image)
}

func (h *AvatarHandler) Remove(w http.ResponseWriter, r *http.Request) {
	claims, ok := httpx.UserFromContext(r.Context())
	if !ok {
		http.Error(w, "Não autenticado", http.StatusUnauthorized)
		return
	}
	if h.service == nil {
		http.Error(w, "Imagem indisponível", http.StatusServiceUnavailable)
		return
	}
	removed, err := h.service.Remove(r.Context(), claims.UserID)
	if err != nil {
		http.Error(w, "Não foi possível remover a foto", http.StatusInternalServerError)
		return
	}
	if removed {
		notifyProfile(r.Context(), h.notifier, claims.UserID)
	}
	w.WriteHeader(http.StatusNoContent)
}
