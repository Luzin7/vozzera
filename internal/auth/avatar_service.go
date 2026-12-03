package auth

import (
	"bytes"
	"context"
	"io"
	"log"
	"path"
	"time"

	"github.com/Luzin7/vozzera-backend/internal/shared/storage"
	"github.com/google/uuid"
)

const maxAvatarBytes = 2 << 20

type AvatarRepository interface {
	SwapAvatar(context.Context, uuid.UUID, string) (string, int32, error)
}

type AvatarStore interface {
	Put(context.Context, string, string, io.Reader, int64) error
	Delete(context.Context, string) error
}

type AvatarInput struct {
	UserID      uuid.UUID
	ContentType string
	Data        []byte
}

type AvatarService struct {
	repo  AvatarRepository
	store AvatarStore
}

func NewAvatarService(repo AvatarRepository, store AvatarStore) *AvatarService {
	return &AvatarService{repo: repo, store: store}
}

func (s *AvatarService) Execute(ctx context.Context, in AvatarInput) (int32, error) {
	if err := storage.ValidateImage(in.Data, in.ContentType, maxAvatarBytes); err != nil {
		return 0, err
	}
	key := path.Join("avatars", in.UserID.String(), uuid.NewString())
	if err := s.store.Put(ctx, key, in.ContentType, bytes.NewReader(in.Data), int64(len(in.Data))); err != nil {
		return 0, err
	}
	oldKey, version, err := s.repo.SwapAvatar(ctx, in.UserID, key)
	if err != nil {
		log.Printf("avatar.swap_failed avatar_orphan=1 user=%s err=%q", in.UserID, err)
		return 0, err
	}
	s.removeOld(ctx, in.UserID, oldKey)
	return version, nil
}

func (s *AvatarService) Remove(ctx context.Context, userID uuid.UUID) (bool, error) {
	oldKey, _, err := s.repo.SwapAvatar(ctx, userID, "")
	if err != nil {
		return false, err
	}
	s.removeOld(ctx, userID, oldKey)
	return oldKey != "", nil
}

func (s *AvatarService) removeOld(ctx context.Context, userID uuid.UUID, oldKey string) {
	if oldKey == "" {
		return
	}
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := s.store.Delete(cleanupCtx, oldKey); err != nil {
		log.Printf("avatar.cleanup_failed avatar_orphan=1 user=%s err=%q", userID, err)
	}
}
