package upload

import (
	"context"
	"errors"
	"github.com/google/uuid"
	"io"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/Luzin7/vozzera-backend/internal/shared/httpx"
	"github.com/Luzin7/vozzera-backend/internal/shared/storage"
)

type RateLimiter interface {
	Allow(context.Context, uuid.UUID) (bool, error)
}

type URLSigner interface {
	PresignGet(context.Context, string, time.Duration) (storage.SignedURL, error)
}
type Handler struct {
	service  *UploadService
	signer   URLSigner
	maxBytes int64
	ttl      time.Duration
	limiter  RateLimiter
}

func NewHandler(service *UploadService, signer URLSigner, maxBytes int64, ttl time.Duration) *Handler {
	return &Handler{service: service, signer: signer, maxBytes: maxBytes, ttl: ttl}
}
func (h *Handler) ConfigureRateLimiter(limiter RateLimiter) { h.limiter = limiter }
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	claims, ok := httpx.UserFromContext(r.Context())
	if !ok {
		http.Error(w, "Não autenticado", http.StatusUnauthorized)
		return
	}
	if h.service == nil {
		http.Error(w, "Envio de imagens indisponível", http.StatusServiceUnavailable)
		return
	}
	if h.limiter != nil {
		allowed, err := h.limiter.Allow(r.Context(), claims.UserID)
		if err != nil {
			http.Error(w, "Envio de imagens temporariamente indisponível", http.StatusServiceUnavailable)
			return
		}
		if !allowed {
			http.Error(w, "Muitos envios. Tente novamente em instantes.", http.StatusTooManyRequests)
			return
		}
	}
	r.Body = http.MaxBytesReader(w, r.Body, h.maxBytes+64*1024)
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
	data, err := io.ReadAll(io.LimitReader(part, h.maxBytes+1))
	if err != nil || int64(len(data)) > h.maxBytes {
		http.Error(w, "Imagem excede o limite", http.StatusRequestEntityTooLarge)
		return
	}
	contentType := strings.TrimSpace(strings.Split(part.Header.Get("Content-Type"), ";")[0])
	if err = storage.ValidateImage(data, contentType, h.maxBytes); err != nil {
		http.Error(w, "Imagem inválida ou não suportada", http.StatusUnsupportedMediaType)
		return
	}
	id, err := h.service.Execute(r.Context(), UploadInput{OwnerID: claims.UserID, ContentType: contentType, Data: data})
	if errors.Is(err, ErrQuotaExceeded) {
		http.Error(w, "Limite de armazenamento atingido", http.StatusRequestEntityTooLarge)
		return
	}
	if err != nil {
		http.Error(w, "Não foi possível enviar a imagem", http.StatusInternalServerError)
		return
	}
	key := path.Join("u", claims.UserID.String(), id.String())
	signed, err := h.signer.PresignGet(r.Context(), key, h.ttl)
	if err != nil {
		http.Error(w, "Não foi possível preparar a imagem", http.StatusInternalServerError)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, struct {
		ID           string    `json:"id"`
		ContentType  string    `json:"content_type"`
		SizeBytes    int64     `json:"size_bytes"`
		URL          string    `json:"url"`
		URLExpiresAt time.Time `json:"url_expires_at"`
	}{ID: id.String(), ContentType: contentType, SizeBytes: int64(len(data)), URL: signed.URL, URLExpiresAt: signed.ExpiresAt})
}
