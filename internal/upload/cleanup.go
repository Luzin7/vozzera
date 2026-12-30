package upload

import (
	"context"
	"log"
	"time"

	"github.com/Luzin7/vozzera-backend/internal/shared/storage"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Cleaner struct {
	pool  *pgxpool.Pool
	store storage.Storage
}

func NewCleaner(pool *pgxpool.Pool, store storage.Storage) *Cleaner {
	return &Cleaner{pool: pool, store: store}
}
func (c *Cleaner) DeleteForMessage(ctx context.Context, id uuid.UUID) error {
	q := New(c.pool)
	rows, err := q.MessageAttachments(ctx, pgtype.UUID{Bytes: id, Valid: true})
	if err != nil {
		return err
	}
	return c.deleteAttachments(ctx, q, rows)
}

func (c *Cleaner) DeleteForDMMessage(ctx context.Context, id uuid.UUID) error {
	q := New(c.pool)
	rows, err := q.DMMessageAttachments(ctx, pgtype.UUID{Bytes: id, Valid: true})
	if err != nil {
		return err
	}
	return c.deleteAttachments(ctx, q, rows)
}

func (c *Cleaner) deleteAttachments(ctx context.Context, q *Queries, rows []Attachment) error {
	for _, item := range rows {
		if err := c.store.Delete(ctx, item.ObjectKey); err != nil {
			return err
		}
		if err := q.DeleteAttachmentByID(ctx, item.ID); err != nil {
			return err
		}
	}
	return nil
}
func (c *Cleaner) sweepOne(ctx context.Context) (bool, error) {
	tx, err := c.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "SET LOCAL lock_timeout = '2s'"); err != nil {
		return false, err
	}
	q := New(tx)
	item, err := q.LockExpired(ctx)
	if err == pgx.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err = c.store.Delete(ctx, item.ObjectKey); err != nil {
		return false, err
	}
	if err = q.DeleteAttachmentByID(ctx, item.ID); err != nil {
		return false, err
	}
	if err = tx.Commit(ctx); err != nil {
		return false, err
	}
	return true, nil
}
func (c *Cleaner) Sweep(ctx context.Context) {
	count, orphaned, missing, failures := 0, 0, 0, 0
	for count < 100 {
		done, err := c.sweepOne(ctx)
		if err != nil {
			failures++
			log.Printf("upload.sweep_failed err=%q", err)
			break
		}
		if !done {
			break
		}
		count++
	}
	objects, err := c.store.List(ctx, "u/")
	if err != nil {
		failures++
		log.Printf("upload.list_failed err=%q", err)
	}
	if err == nil {
		missing, orphaned, failures = c.reconcile(ctx, objects, failures)
	}
	log.Printf("upload.sweep abandoned_swept=%d orphan_swept=%d object_orphan_swept=%d errors=%d", count, missing, orphaned, failures)
}

func (c *Cleaner) reconcile(ctx context.Context, objects []storage.ObjectInfo, failures int) (int, int, int) {
	q := New(c.pool)
	present := make(map[string]bool, len(objects))
	for _, object := range objects {
		present[object.Key] = true
	}
	rows, err := q.OldAttachmentKeys(ctx)
	if err != nil {
		log.Printf("upload.rows_failed err=%q", err)
		return 0, 0, failures + 1
	}
	missing := 0
	for _, row := range rows {
		if present[row.ObjectKey] {
			continue
		}
		if err := q.DeleteAttachmentByID(ctx, row.ID); err != nil {
			failures++
			log.Printf("upload.reconcile_delete_failed level=error attachment_id=%s err=%q", row.ID, err)
			continue
		}
		missing++
	}
	orphaned, orphanErrors := c.removeOrphans(ctx, q, objects)
	return missing, orphaned, failures + orphanErrors
}

func (c *Cleaner) removeOrphans(ctx context.Context, q *Queries, objects []storage.ObjectInfo) (int, int) {
	orphaned, failures := 0, 0
	for _, object := range objects {
		if time.Since(object.LastModified) < 24*time.Hour {
			continue
		}
		exists, err := q.AttachmentKeyExists(ctx, object.Key)
		if err != nil {
			failures++
			log.Printf("upload.orphan_check_failed level=error key=%q err=%q", object.Key, err)
			continue
		}
		if exists {
			continue
		}
		if err := c.store.Delete(ctx, object.Key); err != nil {
			failures++
			log.Printf("upload.orphan_delete_failed level=error key=%q err=%q", object.Key, err)
			continue
		}
		orphaned++
	}
	return orphaned, failures
}

func (c *Cleaner) Run(ctx context.Context) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			sweepCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
			c.Sweep(sweepCtx)
			cancel()
		}
	}
}
