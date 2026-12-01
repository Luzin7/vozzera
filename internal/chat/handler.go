package chat

import (
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/Luzin7/vozzera-backend/internal/shared/httpx"
	"github.com/Luzin7/vozzera-backend/internal/shared/realtime"
)

const nextBeforeHeader = "X-Next-Before"

type UpdateMessageRequest struct {
	Content string `json:"content"`
}

type ReactionRequest struct {
	Emoji string `json:"emoji"`
}

type ChatDeps struct {
	Repo              Repository
	RoomAccess        RoomAccess
	Publisher         realtime.Publisher
	Transactor        Transactor
	AuthMW            func(http.Handler) http.Handler
	AttachmentSigner  AttachmentSigner
	AttachmentTTL     time.Duration
	AttachmentCleaner AttachmentCleaner
}

type Handler struct {
	getMessages    *GetMessagesService
	updateMessage  *UpdateMessageService
	deleteMessage  *DeleteMessageService
	addReaction    *AddReactionService
	removeReaction *RemoveReactionService
	roomAccess     RoomAccess
}

func RegisterHandlers(mux *http.ServeMux, deps ChatDeps) {
	h := &Handler{
		getMessages:    NewGetMessagesService(deps.Repo),
		updateMessage:  NewUpdateMessageService(deps.Repo, deps.Publisher),
		deleteMessage:  NewDeleteMessageService(deps.Repo, deps.Publisher),
		addReaction:    NewAddReactionService(deps.Repo, deps.Publisher, deps.Transactor),
		removeReaction: NewRemoveReactionService(deps.Repo, deps.Publisher),
		roomAccess:     deps.RoomAccess,
	}

	h.getMessages.ConfigureAttachments(deps.AttachmentSigner, deps.AttachmentTTL)
	h.deleteMessage.ConfigureCleaner(deps.AttachmentCleaner)

	mux.Handle("GET /api/rooms/{id}/messages", deps.AuthMW(http.HandlerFunc(h.handleGetMessages)))
	mux.Handle("PATCH /api/rooms/{id}/messages/{content_id}", deps.AuthMW(http.HandlerFunc(h.handleUpdateMessage)))
	mux.Handle("DELETE /api/rooms/{id}/messages/{content_id}", deps.AuthMW(http.HandlerFunc(h.handleDeleteMessage)))
	mux.Handle("POST /api/rooms/{id}/messages/{content_id}/reactions", deps.AuthMW(http.HandlerFunc(h.handleAddReaction)))
	mux.Handle("DELETE /api/rooms/{id}/messages/{content_id}/reactions", deps.AuthMW(http.HandlerFunc(h.handleRemoveReaction)))
}

func (h *Handler) handleGetMessages(w http.ResponseWriter, r *http.Request) {
	roomID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "ID de sala inválido", http.StatusBadRequest)
		return
	}

	claims, ok := httpx.UserFromContext(r.Context())
	if !ok {
		http.Error(w, "Não autenticado", http.StatusUnauthorized)
		return
	}

	if err := h.ensureRoomAccess(r, roomID, claims); err != nil {
		httpx.WriteError(w, err)
		return
	}

	limit := 0
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil {
			limit = n
		}
	}

	out, err := h.getMessages.Execute(r.Context(), GetMessagesInput{
		RoomID: roomID,
		Limit:  limit,
		Before: r.URL.Query().Get("before"),
	})
	if err != nil {
		httpx.WriteError(w, err)
		return
	}

	if out.NextBefore != "" {
		w.Header().Set(nextBeforeHeader, out.NextBefore)
	}
	httpx.WriteJSON(w, http.StatusOK, MessagesPresenterWithAttachments(out.Messages, out.Reactions, out.Attachments))
}

func (h *Handler) handleUpdateMessage(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)

	roomID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "ID de sala inválido", http.StatusBadRequest)
		return
	}

	contentID, err := uuid.Parse(r.PathValue("content_id"))
	if err != nil {
		http.Error(w, "ID de conteúdo inválido", http.StatusBadRequest)
		return
	}

	claims, ok := httpx.UserFromContext(r.Context())
	if !ok {
		http.Error(w, "Não autenticado", http.StatusUnauthorized)
		return
	}

	var req UpdateMessageRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Payload inválido", http.StatusBadRequest)
		return
	}

	if err := h.ensureRoomAccess(r, roomID, claims); err != nil {
		httpx.WriteError(w, err)
		return
	}

	out, err := h.updateMessage.Execute(r.Context(), UpdateMessageInput{
		RoomID:    roomID,
		ContentID: contentID,
		UserID:    claims.UserID,
		Content:   req.Content,
	})
	if err != nil {
		httpx.WriteError(w, err)
		return
	}

	httpx.WriteJSON(w, http.StatusOK, UpdateMessagePresenter(out.Message))
}

func (h *Handler) handleDeleteMessage(w http.ResponseWriter, r *http.Request) {
	roomID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "ID de sala inválido", http.StatusBadRequest)
		return
	}

	contentID, err := uuid.Parse(r.PathValue("content_id"))
	if err != nil {
		http.Error(w, "ID de conteúdo inválido", http.StatusBadRequest)
		return
	}

	claims, ok := httpx.UserFromContext(r.Context())
	if !ok {
		http.Error(w, "Não autenticado", http.StatusUnauthorized)
		return
	}

	if err := h.ensureRoomAccess(r, roomID, claims); err != nil {
		httpx.WriteError(w, err)
		return
	}

	out, err := h.deleteMessage.Execute(r.Context(), DeleteMessageInput{
		RoomID:    roomID,
		ContentID: contentID,
		UserID:    claims.UserID,
		IsMod:     claims.CanModerate(),
	})
	if err != nil {
		httpx.WriteError(w, err)
		return
	}

	httpx.WriteJSON(w, http.StatusOK, DeleteMessagePresenter(out.Message))
}

func (h *Handler) handleAddReaction(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)

	roomID, contentID, claims, ok := reactionRequestContext(w, r)
	if !ok {
		return
	}

	var req ReactionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Payload inválido", http.StatusBadRequest)
		return
	}

	if err := h.ensureRoomAccess(r, roomID, claims); err != nil {
		httpx.WriteError(w, err)
		return
	}

	out, err := h.addReaction.Execute(r.Context(), ReactionInput{
		RoomID:    roomID,
		MessageID: contentID,
		UserID:    claims.UserID,
		Username:  claims.Username,
		Emoji:     req.Emoji,
	})
	if err != nil {
		httpx.WriteError(w, err)
		return
	}

	httpx.WriteJSON(w, http.StatusOK, ReactionPresenter(out.Reaction))
}

func (h *Handler) handleRemoveReaction(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)

	roomID, contentID, claims, ok := reactionRequestContext(w, r)
	if !ok {
		return
	}

	var req ReactionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Payload inválido", http.StatusBadRequest)
		return
	}

	if err := h.ensureRoomAccess(r, roomID, claims); err != nil {
		httpx.WriteError(w, err)
		return
	}

	out, err := h.removeReaction.Execute(r.Context(), ReactionInput{
		RoomID:    roomID,
		MessageID: contentID,
		UserID:    claims.UserID,
		Username:  claims.Username,
		Emoji:     req.Emoji,
	})
	if err != nil {
		httpx.WriteError(w, err)
		return
	}

	httpx.WriteJSON(w, http.StatusOK, ReactionPresenter(out.Reaction))
}

func reactionRequestContext(w http.ResponseWriter, r *http.Request) (uuid.UUID, uuid.UUID, httpx.UserClaims, bool) {
	roomID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "ID de sala inválido", http.StatusBadRequest)
		return uuid.Nil, uuid.Nil, httpx.UserClaims{}, false
	}

	contentID, err := uuid.Parse(r.PathValue("content_id"))
	if err != nil {
		http.Error(w, "ID de conteúdo inválido", http.StatusBadRequest)
		return uuid.Nil, uuid.Nil, httpx.UserClaims{}, false
	}

	claims, ok := httpx.UserFromContext(r.Context())
	if !ok {
		http.Error(w, "Não autenticado", http.StatusUnauthorized)
		return uuid.Nil, uuid.Nil, httpx.UserClaims{}, false
	}

	return roomID, contentID, claims, true
}

func (h *Handler) ensureRoomAccess(r *http.Request, roomID uuid.UUID, claims httpx.UserClaims) error {
	if h.roomAccess == nil {
		return nil
	}

	allowed, err := h.roomAccess.CanAccess(r.Context(), roomID, claims)
	if err != nil {
		return ErrGetMessages(err)
	}
	if !allowed {
		return ErrRoomNotFound
	}
	return nil
}
