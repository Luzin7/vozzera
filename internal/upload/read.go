package upload

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/Luzin7/vozzera-backend/internal/shared/httpx"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type AttachmentReader interface {
	GetMessageAttachment(context.Context, uuid.UUID) (GetMessageAttachmentRow, error)
}
type RoomAccess interface {
	CanAccess(context.Context, uuid.UUID, httpx.UserClaims) (bool, error)
}
type ReadHandler struct {
	reader AttachmentReader
	access RoomAccess
	signer URLSigner
	ttl    time.Duration
}

func NewReadHandler(reader AttachmentReader, access RoomAccess, signer URLSigner, ttl time.Duration) *ReadHandler {
	return &ReadHandler{reader: reader, access: access, signer: signer, ttl: ttl}
}
func (h *ReadHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	claims, ok := httpx.UserFromContext(r.Context())
	if !ok {
		http.Error(w, "Não autenticado", http.StatusUnauthorized)
		return
	}
	if h.reader == nil || h.signer == nil {
		http.Error(w, "Imagens indisponíveis", http.StatusServiceUnavailable)
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	item, err := h.reader.GetMessageAttachment(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "Não foi possível carregar a imagem", http.StatusInternalServerError)
		return
	}
	allowed, err := h.access.CanAccess(r.Context(), item.RoomID, claims)
	if err != nil {
		http.Error(w, "Não foi possível carregar a imagem", http.StatusInternalServerError)
		return
	}
	if !allowed {
		http.NotFound(w, r)
		return
	}
	signed, err := h.signer.PresignGet(r.Context(), item.ObjectKey, h.ttl)
	if err != nil {
		http.Error(w, "Não foi possível carregar a imagem", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, http.StatusOK, struct {
		URL       string    `json:"url"`
		ExpiresAt time.Time `json:"url_expires_at"`
	}{URL: signed.URL, ExpiresAt: signed.ExpiresAt})
}
