package dm

import (
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/Luzin7/vozzera-backend/internal/shared/httpx"
	"github.com/Luzin7/vozzera-backend/internal/shared/messaging"
	"github.com/Luzin7/vozzera-backend/internal/shared/realtime"
	"github.com/google/uuid"
)

const (
	nextBeforeHeader     = "X-Next-Before"
	maxBodyBytes         = 4096
	errMsgUnauthorized   = "Não autenticado"
	errMsgInvalidPayload = "Payload inválido"
)

type openConversationRequest struct {
	PeerUserID uuid.UUID `json:"peer_user_id"`
}

type updateMessageRequest struct {
	Content string `json:"content"`
}

type reactionRequest struct {
	Emoji string `json:"emoji"`
}

type Deps struct {
	Repo              Repository
	Publisher         realtime.Publisher
	Transactor        Transactor
	AuthMW            func(http.Handler) http.Handler
	AttachmentSigner  messaging.AttachmentSigner
	AttachmentTTL     time.Duration
	AttachmentCleaner AttachmentCleaner
}

type Handler struct {
	conversations  *ConversationService
	getMessages    *GetMessagesService
	updateMessage  *UpdateMessageService
	deleteMessage  *DeleteMessageService
	addReaction    *AddReactionService
	removeReaction *RemoveReactionService
}

func RegisterHandlers(mux *http.ServeMux, deps Deps) {
	h := &Handler{
		conversations:  NewConversationService(deps.Repo),
		getMessages:    NewGetMessagesService(deps.Repo),
		updateMessage:  NewUpdateMessageService(deps.Repo, deps.Publisher),
		deleteMessage:  NewDeleteMessageService(deps.Repo, deps.Publisher),
		addReaction:    NewAddReactionService(deps.Repo, deps.Publisher, deps.Transactor),
		removeReaction: NewRemoveReactionService(deps.Repo, deps.Publisher),
	}
	h.getMessages.ConfigureAttachments(deps.AttachmentSigner, deps.AttachmentTTL)
	h.deleteMessage.ConfigureCleaner(deps.AttachmentCleaner)

	mux.Handle("POST /api/dms", deps.AuthMW(http.HandlerFunc(h.handleOpenConversation)))
	mux.Handle("GET /api/dms", deps.AuthMW(http.HandlerFunc(h.handleListConversations)))
	mux.Handle("GET /api/dms/{id}/messages", deps.AuthMW(http.HandlerFunc(h.handleGetMessages)))
	mux.Handle("PATCH /api/dms/{id}/messages/{content_id}", deps.AuthMW(http.HandlerFunc(h.handleUpdateMessage)))
	mux.Handle("DELETE /api/dms/{id}/messages/{content_id}", deps.AuthMW(http.HandlerFunc(h.handleDeleteMessage)))
	mux.Handle("POST /api/dms/{id}/messages/{content_id}/reactions", deps.AuthMW(http.HandlerFunc(h.handleAddReaction)))
	mux.Handle("DELETE /api/dms/{id}/messages/{content_id}/reactions", deps.AuthMW(http.HandlerFunc(h.handleRemoveReaction)))
}

func (h *Handler) handleOpenConversation(w http.ResponseWriter, r *http.Request) {
	claims, ok := httpx.UserFromContext(r.Context())
	if !ok {
		http.Error(w, errMsgUnauthorized, http.StatusUnauthorized)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	var req openConversationRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, errMsgInvalidPayload, http.StatusBadRequest)
		return
	}
	row, err := h.conversations.Open(r.Context(), claims.UserID, req.PeerUserID)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, ConversationPresenter(row))
}

func (h *Handler) handleListConversations(w http.ResponseWriter, r *http.Request) {
	claims, ok := httpx.UserFromContext(r.Context())
	if !ok {
		http.Error(w, errMsgUnauthorized, http.StatusUnauthorized)
		return
	}
	rows, err := h.conversations.List(r.Context(), claims.UserID)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, ConversationsPresenter(rows))
}

func (h *Handler) handleGetMessages(w http.ResponseWriter, r *http.Request) {
	claims, ok := httpx.UserFromContext(r.Context())
	if !ok {
		http.Error(w, errMsgUnauthorized, http.StatusUnauthorized)
		return
	}
	convID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "ID de conversa inválido", http.StatusBadRequest)
		return
	}
	limit := 0
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, parseErr := strconv.Atoi(raw); parseErr == nil {
			limit = n
		}
	}
	out, err := h.getMessages.Execute(r.Context(), GetMessagesInput{
		ConversationID: convID,
		UserID:         claims.UserID,
		Limit:          limit,
		Before:         r.URL.Query().Get("before"),
	})
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	if out.NextBefore != "" {
		w.Header().Set(nextBeforeHeader, out.NextBefore)
	}
	httpx.WriteJSON(w, http.StatusOK, MessagesPresenter(out.Messages, out.Reactions, out.Attachments))
}

func (h *Handler) handleUpdateMessage(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	convID, contentID, claims, ok := messageRequestContext(w, r)
	if !ok {
		return
	}
	var req updateMessageRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, errMsgInvalidPayload, http.StatusBadRequest)
		return
	}
	msg, err := h.updateMessage.Execute(r.Context(), UpdateMessageInput{
		ConversationID: convID,
		ContentID:      contentID,
		UserID:         claims.UserID,
		Content:        req.Content,
	})
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, UpdateMessagePresenter(msg))
}

func (h *Handler) handleDeleteMessage(w http.ResponseWriter, r *http.Request) {
	convID, contentID, claims, ok := messageRequestContext(w, r)
	if !ok {
		return
	}
	msg, err := h.deleteMessage.Execute(r.Context(), DeleteMessageInput{
		ConversationID: convID,
		ContentID:      contentID,
		UserID:         claims.UserID,
	})
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, DeleteMessagePresenter(msg))
}

func (h *Handler) handleAddReaction(w http.ResponseWriter, r *http.Request) {
	in, ok := parseReactionRequest(w, r)
	if !ok {
		return
	}
	reaction, err := h.addReaction.Execute(r.Context(), in)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, ReactionPresenter(reaction))
}

func (h *Handler) handleRemoveReaction(w http.ResponseWriter, r *http.Request) {
	in, ok := parseReactionRequest(w, r)
	if !ok {
		return
	}
	reaction, err := h.removeReaction.Execute(r.Context(), in)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, ReactionPresenter(reaction))
}

func parseReactionRequest(w http.ResponseWriter, r *http.Request) (ReactionInput, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	convID, contentID, claims, ok := messageRequestContext(w, r)
	if !ok {
		return ReactionInput{}, false
	}
	var req reactionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, errMsgInvalidPayload, http.StatusBadRequest)
		return ReactionInput{}, false
	}
	return ReactionInput{
		ConversationID: convID,
		MessageID:      contentID,
		UserID:         claims.UserID,
		Username:       claims.Username,
		Emoji:          req.Emoji,
	}, true
}

func messageRequestContext(w http.ResponseWriter, r *http.Request) (uuid.UUID, uuid.UUID, httpx.UserClaims, bool) {
	claims, ok := httpx.UserFromContext(r.Context())
	if !ok {
		http.Error(w, errMsgUnauthorized, http.StatusUnauthorized)
		return uuid.Nil, uuid.Nil, httpx.UserClaims{}, false
	}
	convID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "ID de conversa inválido", http.StatusBadRequest)
		return uuid.Nil, uuid.Nil, httpx.UserClaims{}, false
	}
	contentID, err := uuid.Parse(r.PathValue("content_id"))
	if err != nil {
		http.Error(w, "ID de conteúdo inválido", http.StatusBadRequest)
		return uuid.Nil, uuid.Nil, httpx.UserClaims{}, false
	}
	return convID, contentID, claims, true
}
