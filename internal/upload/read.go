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

const imageReadError = "Não foi possível carregar a imagem"

type AttachmentReader interface {
	GetMessageAttachment(context.Context, uuid.UUID) (GetMessageAttachmentRow, error)
}
type DMAttachmentReader interface {
	GetDMMessageAttachment(context.Context, uuid.UUID) (GetDMMessageAttachmentRow, error)
}
type RoomAccess interface {
	CanAccess(context.Context, uuid.UUID, httpx.UserClaims) (bool, error)
}
type DMAccess interface {
	CanAccess(context.Context, uuid.UUID, uuid.UUID) (bool, error)
}
type ReadHandler struct {
	reader   AttachmentReader
	access   RoomAccess
	dmReader DMAttachmentReader
	dmAccess DMAccess
	signer   URLSigner
	ttl      time.Duration
}

func NewReadHandler(reader AttachmentReader, access RoomAccess, signer URLSigner, ttl time.Duration) *ReadHandler {
	return &ReadHandler{reader: reader, access: access, signer: signer, ttl: ttl}
}

func (h *ReadHandler) ConfigureDMs(dmReader DMAttachmentReader, dmAccess DMAccess) {
	h.dmReader = dmReader
	h.dmAccess = dmAccess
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
	objectKey, allowed, err := h.resolveAuthorizedKey(r.Context(), id, claims)
	if errors.Is(err, pgx.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, imageReadError, http.StatusInternalServerError)
		return
	}
	if !allowed {
		http.NotFound(w, r)
		return
	}
	signed, err := h.signer.PresignGet(r.Context(), objectKey, h.ttl)
	if err != nil {
		http.Error(w, imageReadError, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, http.StatusOK, struct {
		URL       string    `json:"url"`
		ExpiresAt time.Time `json:"url_expires_at"`
	}{URL: signed.URL, ExpiresAt: signed.ExpiresAt})
}

func (h *ReadHandler) resolveAuthorizedKey(ctx context.Context, id uuid.UUID, claims httpx.UserClaims) (string, bool, error) {
	item, err := h.reader.GetMessageAttachment(ctx, id)
	if err == nil {
		allowed, accessErr := h.access.CanAccess(ctx, item.RoomID, claims)
		return item.ObjectKey, allowed, accessErr
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", false, err
	}
	if h.dmReader == nil || h.dmAccess == nil {
		return "", false, pgx.ErrNoRows
	}
	dmItem, dmErr := h.dmReader.GetDMMessageAttachment(ctx, id)
	if dmErr != nil {
		return "", false, dmErr
	}
	allowed, accessErr := h.dmAccess.CanAccess(ctx, dmItem.DmConversationID, claims.UserID)
	return dmItem.ObjectKey, allowed, accessErr
}
