package upload

import (
	"context"
	"errors"
	"log"
	"path"
	"time"

	"github.com/Luzin7/vozzera-backend/internal/shared/storage"
	"github.com/google/uuid"
)

var ErrQuotaExceeded = errors.New("limite de armazenamento atingido")

type UploadRepository interface {
	OwnerBytes(context.Context, uuid.UUID) (int64, error)
	Create(context.Context, CreateAttachmentParams) error
}
type OwnerTransactor interface {
	WithinOwner(context.Context, uuid.UUID, func(UploadRepository) error) error
}
type ObjectWriter interface {
	Put(context.Context, string, string, []byte) error
	Delete(context.Context, string) error
}
type UploadInput struct {
	OwnerID     uuid.UUID
	ContentType string
	Data        []byte
}
type UploadService struct {
	transactor OwnerTransactor
	objects    ObjectWriter
	quota      int64
	maxBytes   int64
}

func NewUploadService(transactor OwnerTransactor, objects ObjectWriter, quota int64) *UploadService {
	return &UploadService{transactor: transactor, objects: objects, quota: quota, maxBytes: 8 << 20}
}
func (s *UploadService) Execute(ctx context.Context, in UploadInput) (uuid.UUID, error) {
	if err := storage.ValidateImage(in.Data, in.ContentType, s.maxBytes); err != nil {
		return uuid.Nil, err
	}
	id := uuid.New()
	key := path.Join("u", in.OwnerID.String(), id.String())
	err := s.transactor.WithinOwner(ctx, in.OwnerID, func(repo UploadRepository) error {
		used, err := repo.OwnerBytes(ctx, in.OwnerID)
		if err != nil {
			return err
		}
		if used > s.quota-int64(len(in.Data)) {
			return ErrQuotaExceeded
		}
		if err = s.objects.Put(ctx, key, in.ContentType, in.Data); err != nil {
			return err
		}
		createErr := repo.Create(ctx, CreateAttachmentParams{ID: id, OwnerID: in.OwnerID, ObjectKey: key, ContentType: in.ContentType, SizeBytes: int64(len(in.Data))})
		if createErr == nil {
			return nil
		}
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if cleanupErr := s.objects.Delete(cleanupCtx, key); cleanupErr != nil {
			log.Printf("upload.cleanup_failed key=%q err=%q", key, cleanupErr)
		}
		return createErr
	})
	if err == nil {
		return id, nil
	}

	return uuid.Nil, err
}
