package tracking

import (
	"encoding/json"
	"net/http"

	"github.com/Luzin7/vozzera-backend/internal/shared/httpx"
)

const maxTrackingBodyBytes = 1024

type UpdateTimezoneRequest struct {
	Timezone string `json:"timezone"`
}

type UpdateTimezoneResponse struct {
	Timezone string `json:"timezone"`
}

type AppOpenRequest struct {
	Platform string `json:"platform"`
}

type HandlerDeps struct {
	Service *Service
	AuthMW  func(http.Handler) http.Handler
}

type Handler struct {
	service *Service
}

func RegisterHandlers(mux *http.ServeMux, deps HandlerDeps) {
	h := &Handler{service: deps.Service}
	mux.Handle("PATCH /api/me/timezone", deps.AuthMW(http.HandlerFunc(h.handleUpdateTimezone)))
	mux.Handle("POST /api/activity/app-open", deps.AuthMW(http.HandlerFunc(h.handleAppOpen)))
}

func (h *Handler) handleUpdateTimezone(w http.ResponseWriter, r *http.Request) {
	claims, ok := httpx.UserFromContext(r.Context())
	if !ok {
		http.Error(w, "Não autenticado", http.StatusUnauthorized)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxTrackingBodyBytes)
	var req UpdateTimezoneRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Payload inválido", http.StatusBadRequest)
		return
	}

	tz, err := h.service.UpdateTimezone(r.Context(), claims.UserID, req.Timezone)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}

	w.Header().Set("Cache-Control", "private, no-store")
	httpx.WriteJSON(w, http.StatusOK, UpdateTimezoneResponse{Timezone: tz})
}

func (h *Handler) handleAppOpen(w http.ResponseWriter, r *http.Request) {
	claims, ok := httpx.UserFromContext(r.Context())
	if !ok {
		http.Error(w, "Não autenticado", http.StatusUnauthorized)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxTrackingBodyBytes)
	var req AppOpenRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Payload inválido", http.StatusBadRequest)
		return
	}

	resp, err := h.service.RecordAppOpen(r.Context(), claims.UserID, req.Platform)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}

	w.Header().Set("Cache-Control", "private, no-store")
	httpx.WriteJSON(w, http.StatusOK, resp)
}
