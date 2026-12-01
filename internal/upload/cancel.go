package upload

import (
	"context"
	"errors"
	"net/http"

	"github.com/Luzin7/vozzera-backend/internal/shared/httpx"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type CancelHandler struct {
	pool    *pgxpool.Pool
	objects ObjectWriter
}

func NewCancelHandler(pool *pgxpool.Pool, objects ObjectWriter) *CancelHandler {
	return &CancelHandler{pool: pool, objects: objects}
}
func (h *CancelHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	claims, ok := httpx.UserFromContext(r.Context())
	if !ok {
		http.Error(w, "Não autenticado", http.StatusUnauthorized)
		return
	}
	if h.pool == nil || h.objects == nil {
		http.Error(w, "Imagens indisponíveis", http.StatusServiceUnavailable)
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	err = h.cancel(r.Context(), id, claims.UserID)
	if errors.Is(err, pgx.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "Não foi possível remover a imagem", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
func (h *CancelHandler) cancel(ctx context.Context, id, owner uuid.UUID) error {
	tx, err := h.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "SET LOCAL lock_timeout = '2s'"); err != nil {
		return err
	}
	q := New(tx)
	item, err := q.LockUnattached(ctx, LockUnattachedParams{ID: id, OwnerID: owner})
	if err != nil {
		return err
	}
	if err = h.objects.Delete(ctx, item.ObjectKey); err != nil {
		return err
	}
	if _, err = q.DeleteUnattached(ctx, DeleteUnattachedParams{ID: id, OwnerID: owner}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
