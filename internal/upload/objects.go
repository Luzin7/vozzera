package upload

import (
	"bytes"
	"context"

	"github.com/Luzin7/vozzera-backend/internal/shared/storage"
)

type StorageWriter struct{ storage storage.Storage }

func NewStorageWriter(s storage.Storage) *StorageWriter { return &StorageWriter{storage: s} }
func (w *StorageWriter) Put(ctx context.Context, key, contentType string, data []byte) error {
	return w.storage.Put(ctx, key, contentType, bytes.NewReader(data), int64(len(data)))
}
func (w *StorageWriter) Delete(ctx context.Context, key string) error {
	return w.storage.Delete(ctx, key)
}
