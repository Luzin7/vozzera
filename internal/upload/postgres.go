package upload

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PgOwnerTransactor struct{ pool *pgxpool.Pool }

func NewPgOwnerTransactor(pool *pgxpool.Pool) *PgOwnerTransactor {
	return &PgOwnerTransactor{pool: pool}
}
func (t *PgOwnerTransactor) WithinOwner(ctx context.Context, owner uuid.UUID, fn func(UploadRepository) error) error {
	tx, err := t.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "SET LOCAL lock_timeout = '2s'"); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, "SET LOCAL statement_timeout = '5s'"); err != nil {
		return err
	}
	q := New(tx)
	if _, err = q.LockOwner(ctx, owner); err != nil {
		return err
	}
	if err = fn(&pgUploadRepository{queries: q}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

type pgUploadRepository struct{ queries *Queries }

func (r *pgUploadRepository) OwnerBytes(ctx context.Context, owner uuid.UUID) (int64, error) {
	return r.queries.OwnerBytes(ctx, owner)
}
func (r *pgUploadRepository) Create(ctx context.Context, params CreateAttachmentParams) error {
	_, err := r.queries.CreateAttachment(ctx, params)
	return err
}
