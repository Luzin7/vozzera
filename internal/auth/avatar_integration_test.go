package auth

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"io"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

type concurrentAvatarStore struct {
	mu      sync.Mutex
	objects map[string][]byte
}

func (s *concurrentAvatarStore) Put(_ context.Context, key, _ string, body io.Reader, _ int64) error {
	data, err := io.ReadAll(body)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.objects[key] = data
	return nil
}
func (s *concurrentAvatarStore) Delete(_ context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.objects, key)
	return nil
}

func TestConcurrentAvatarReplacement(t *testing.T) {
	dbURL := os.Getenv("VOZZERA_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("VOZZERA_TEST_DATABASE_URL não definido")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	id := uuid.New()
	_, err = pool.Exec(ctx, `INSERT INTO users (id,username,password_hash,email) VALUES ($1,$2,'x',$3)`, id, id.String(), id.String()+"@test.local")
	if err != nil {
		t.Fatal(err)
	}
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	store := &concurrentAvatarStore{objects: map[string][]byte{}}
	svc := NewAvatarService(NewPgAvatarRepository(pool), store)
	start := make(chan struct{})
	results := make([]error, 2)
	var wg sync.WaitGroup
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, results[i] = svc.Execute(ctx, AvatarInput{UserID: id, ContentType: "image/png", Data: data.Bytes()})
		}(i)
	}
	close(start)
	wg.Wait()
	for _, err := range results {
		if err != nil {
			t.Fatal(err)
		}
	}
	row, err := New(pool).GetUserAvatar(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if row.AvatarVersion != 2 || len(store.objects) != 1 || len(store.objects[row.AvatarKey]) == 0 {
		t.Fatalf("version=%d objects=%d", row.AvatarVersion, len(store.objects))
	}
}

func TestRemoveMissingAvatarDoesNotChangeVersion(t *testing.T) {
	dbURL := os.Getenv("VOZZERA_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("VOZZERA_TEST_DATABASE_URL não definido")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	id := uuid.New()
	_, err = pool.Exec(ctx, `INSERT INTO users (id,username,password_hash,email) VALUES ($1,$2,'x',$3)`, id, id.String(), id.String()+"@test.local")
	if err != nil {
		t.Fatal(err)
	}
	repo := NewPgAvatarRepository(pool)
	for range 2 {
		_, version, err := repo.SwapAvatar(ctx, id, "")
		if err != nil || version != 0 {
			t.Fatalf("remoção vazia: version=%d err=%v", version, err)
		}
	}
}

func TestAvatarRetriesAfterRowLockTimeout(t *testing.T) {
	dbURL := os.Getenv("VOZZERA_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("VOZZERA_TEST_DATABASE_URL não definido")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	id := uuid.New()
	_, err = pool.Exec(ctx, `INSERT INTO users (id,username,password_hash,email) VALUES ($1,$2,'x',$3)`, id, id.String(), id.String()+"@test.local")
	if err != nil {
		t.Fatal(err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, `SELECT id FROM users WHERE id=$1 FOR UPDATE`, id); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatal(err)
	}
	released := make(chan error, 1)
	time.AfterFunc(2300*time.Millisecond, func() { released <- tx.Rollback(ctx) })
	oldKey, version, err := NewPgAvatarRepository(pool).SwapAvatar(ctx, id, "avatars/test")
	if rollbackErr := <-released; rollbackErr != nil {
		t.Fatal(rollbackErr)
	}
	if err != nil || oldKey != "" || version != 1 {
		t.Fatalf("troca após espera: old=%q version=%d err=%v", oldKey, version, err)
	}
}
