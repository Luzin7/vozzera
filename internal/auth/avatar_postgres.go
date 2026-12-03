package auth

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PgAvatarRepository struct {
	pool *pgxpool.Pool
}

func NewPgAvatarRepository(pool *pgxpool.Pool) *PgAvatarRepository {
	return &PgAvatarRepository{pool: pool}
}

func (r *PgAvatarRepository) SwapAvatar(ctx context.Context, userID uuid.UUID, key string) (string, int32, error) {
	for attempt := 0; ; attempt++ {
		oldKey, version, err := r.swapAvatarOnce(ctx, userID, key)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "55P03" || ctx.Err() != nil || attempt == 2 {
			return oldKey, version, err
		}
	}
}

func (r *PgAvatarRepository) swapAvatarOnce(ctx context.Context, userID uuid.UUID, key string) (string, int32, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return "", 0, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "SET LOCAL lock_timeout = '2s'"); err != nil {
		return "", 0, err
	}
	q := New(tx)
	old, err := q.LockUserAvatar(ctx, userID)
	if err != nil {
		return "", 0, err
	}
	if key == "" && old.AvatarKey == "" {
		return "", old.AvatarVersion, nil
	}
	version, err := q.SetUserAvatar(ctx, SetUserAvatarParams{ID: userID, AvatarKey: key})
	if err != nil {
		return "", 0, err
	}
	if err = tx.Commit(ctx); err != nil {
		return "", 0, err
	}
	return old.AvatarKey, version, nil
}
