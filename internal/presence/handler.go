package presence

import (
	"context"
	"net/http"
	"time"

	"github.com/Luzin7/vozzera-backend/internal/shared/httpx"
	"github.com/Luzin7/vozzera-backend/internal/shared/realtime"
	"github.com/google/uuid"
)

type HandlerDeps struct {
	Service *Service
	AuthMW  func(http.Handler) http.Handler
}

type Handler struct {
	svc *Service
}

func RegisterHandlers(
	mux *http.ServeMux,
	deps HandlerDeps,
) {
	h := &Handler{
		svc: deps.Service,
	}

	mux.Handle(
		"GET /api/presence",
		deps.AuthMW(
			http.HandlerFunc(h.handlePresence),
		),
	)
}

func (h *Handler) handlePresence(
	w http.ResponseWriter,
	r *http.Request,
) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	allUsers, err := h.svc.stats.ListUsers(ctx)
	if err != nil {
		httpx.WriteJSON(
			w,
			http.StatusInternalServerError,
			map[string]string{"error": "Erro ao carregar lista de usuários"},
		)
		return
	}

	h.svc.totalMu.RLock()
	total := h.svc.total
	h.svc.totalMu.RUnlock()

	h.svc.mu.RLock()
	online := int64(len(h.svc.onlineUsers))
	onlineMap := make(map[uuid.UUID]bool, len(h.svc.onlineUsers))
	for id := range h.svc.onlineUsers {
		onlineMap[id] = true
	}

	onlineFallback := make(map[uuid.UUID]realtime.UserPresence, len(h.svc.onlineUsers))
	for id, user := range h.svc.onlineUsers {
		onlineFallback[id] = realtime.UserPresence{UserID: id, Username: user.Username}
	}
	h.svc.mu.RUnlock()

	onlineList := make([]realtime.UserPresence, 0, len(onlineFallback))
	offlineUsers := make([]realtime.UserPresence, 0, len(allUsers))
	for _, user := range allUsers {
		if onlineMap[user.UserID] {
			onlineList = append(onlineList, user)
			delete(onlineFallback, user.UserID)
			continue
		}
		offlineUsers = append(offlineUsers, user)
	}
	for _, user := range onlineFallback {
		onlineList = append(onlineList, user)
	}

	httpx.WriteJSON(
		w,
		http.StatusOK,
		PresenceSnapshotPayload{
			Online:       online,
			Offline:      total - online,
			Total:        total,
			OnlineUsers:  onlineList,
			OfflineUsers: offlineUsers,
		},
	)
}
