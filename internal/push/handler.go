package push

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/Luzin7/vozzera-backend/internal/shared/httpx"
)

const (
	maxBodyBytes    = 4096
	maxP256dhLen    = 256
	maxAuthLen      = 64
	maxUserAgentLen = 512
	cacheNoStore    = "private, no-store"
)

type ConfigResponse struct {
	Enabled   bool   `json:"enabled"`
	PublicKey string `json:"public_key"`
}

type subscribeRequest struct {
	Endpoint string `json:"endpoint"`
	P256dh   string `json:"p256dh"`
	Auth     string `json:"auth"`
}

type unsubscribeRequest struct {
	Endpoint string `json:"endpoint"`
}

type HandlerDeps struct {
	Repo      Repository
	AuthMW    func(http.Handler) http.Handler
	Enabled   bool
	PublicKey string
	Resolver  Resolver
}

type Handler struct {
	repo      Repository
	enabled   bool
	publicKey string
	resolver  Resolver
}

func RegisterHandlers(mux *http.ServeMux, deps HandlerDeps) {
	publicKey := ""
	if deps.Enabled {
		publicKey = deps.PublicKey
	}
	h := &Handler{
		repo:      deps.Repo,
		enabled:   deps.Enabled,
		publicKey: publicKey,
		resolver:  deps.Resolver,
	}

	mux.Handle("GET /api/push/config", deps.AuthMW(http.HandlerFunc(h.handleConfig)))
	mux.Handle("POST /api/push/subscriptions", deps.AuthMW(http.HandlerFunc(h.handleSubscribe)))
	mux.Handle("DELETE /api/push/subscriptions", deps.AuthMW(http.HandlerFunc(h.handleUnsubscribe)))
}

func (h *Handler) handleConfig(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", cacheNoStore)
	if _, ok := httpx.UserFromContext(r.Context()); !ok {
		http.Error(w, "Não autenticado", http.StatusUnauthorized)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, ConfigResponse{
		Enabled:   h.enabled,
		PublicKey: h.publicKey,
	})
}

func (h *Handler) handleSubscribe(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", cacheNoStore)
	claims, ok := httpx.UserFromContext(r.Context())
	if !ok {
		http.Error(w, "Não autenticado", http.StatusUnauthorized)
		return
	}
	if !h.enabled {
		httpx.WriteError(w, ErrPushDisabled)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	var req subscribeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpx.WriteError(w, ErrInvalidPayload)
		return
	}

	req.Endpoint = strings.TrimSpace(req.Endpoint)
	req.P256dh = strings.TrimSpace(req.P256dh)
	req.Auth = strings.TrimSpace(req.Auth)

	if !isValidSubscriptionKey(req.P256dh, maxP256dhLen) || !isValidSubscriptionKey(req.Auth, maxAuthLen) {
		httpx.WriteError(w, ErrInvalidSubscription)
		return
	}
	if _, err := ValidateEndpointWithResolver(r.Context(), req.Endpoint, h.resolver); err != nil {
		httpx.WriteError(w, ErrInvalidEndpoint)
		return
	}

	err := h.repo.UpsertPushSubscription(r.Context(), UpsertPushSubscriptionParams{
		UserID:    claims.UserID,
		Endpoint:  req.Endpoint,
		P256dh:    req.P256dh,
		Auth:      req.Auth,
		UserAgent: truncateUserAgent(r.UserAgent()),
	})
	if err != nil {
		httpx.WriteError(w, ErrSaveSubscription(err))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) handleUnsubscribe(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", cacheNoStore)
	claims, ok := httpx.UserFromContext(r.Context())
	if !ok {
		http.Error(w, "Não autenticado", http.StatusUnauthorized)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	var req unsubscribeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpx.WriteError(w, ErrInvalidPayload)
		return
	}

	req.Endpoint = strings.TrimSpace(req.Endpoint)
	if len(req.Endpoint) == 0 || len(req.Endpoint) > maxEndpointLength {
		httpx.WriteError(w, ErrInvalidEndpoint)
		return
	}

	err := h.repo.DeletePushSubscriptionByOwner(r.Context(), DeletePushSubscriptionByOwnerParams{
		Endpoint: req.Endpoint,
		UserID:   claims.UserID,
	})
	if err != nil {
		httpx.WriteError(w, ErrDeleteSubscription(err))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func isValidSubscriptionKey(raw string, maxLen int) bool {
	if raw == "" || len(raw) > maxLen {
		return false
	}
	decoded, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		decoded, err = base64.URLEncoding.DecodeString(raw)
	}
	return err == nil && len(decoded) > 0
}

func truncateUserAgent(ua string) string {
	trimmed := strings.TrimSpace(ua)
	runes := []rune(trimmed)
	if len(runes) <= maxUserAgentLen {
		return trimmed
	}
	return string(runes[:maxUserAgentLen])
}
