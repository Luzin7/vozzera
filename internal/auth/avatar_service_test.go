package auth

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"io"
	"testing"

	"github.com/google/uuid"
)

type avatarRepoStub struct {
	key     string
	version int32
}

func (r *avatarRepoStub) SwapAvatar(_ context.Context, _ uuid.UUID, key string) (string, int32, error) {
	old := r.key
	r.key = key
	r.version++
	return old, r.version, nil
}

type avatarStoreStub struct {
	objects map[string][]byte
}

func (s *avatarStoreStub) Put(_ context.Context, key, _ string, body io.Reader, _ int64) error {
	data, err := io.ReadAll(body)
	if err == nil {
		s.objects[key] = data
	}
	return err
}
func (s *avatarStoreStub) Delete(_ context.Context, key string) error {
	delete(s.objects, key)
	return nil
}

func TestAvatarReplacementCreatesNewVersion(t *testing.T) {
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	repo := &avatarRepoStub{}
	store := &avatarStoreStub{objects: map[string][]byte{}}
	svc := NewAvatarService(repo, store)
	id := uuid.New()
	first, err := svc.Execute(context.Background(), AvatarInput{UserID: id, ContentType: "image/png", Data: data.Bytes()})
	if err != nil {
		t.Fatal(err)
	}
	old := repo.key
	second, err := svc.Execute(context.Background(), AvatarInput{UserID: id, ContentType: "image/png", Data: data.Bytes()})
	if err != nil {
		t.Fatal(err)
	}
	if first != 1 || second != 2 || old == repo.key || len(store.objects) != 1 || store.objects[old] != nil {
		t.Fatalf("first=%d second=%d objects=%d", first, second, len(store.objects))
	}
}

func TestAvatarRemovalClearsStoredImage(t *testing.T) {
	repo := &avatarRepoStub{key: "avatars/old", version: 1}
	store := &avatarStoreStub{objects: map[string][]byte{"avatars/old": {1}}}
	svc := NewAvatarService(repo, store)
	removed, err := svc.Remove(context.Background(), uuid.New())
	if err != nil || !removed {
		t.Fatalf("removed=%v err=%v", removed, err)
	}
	if repo.key != "" || repo.version != 2 || len(store.objects) != 0 {
		t.Fatalf("key=%q version=%d objects=%d", repo.key, repo.version, len(store.objects))
	}
}
