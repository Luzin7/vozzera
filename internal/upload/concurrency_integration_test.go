package upload

import (
	"context"
	"errors"
	"github.com/Luzin7/vozzera-backend/internal/shared/storage"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

type memoryWriter struct {
	mu     sync.Mutex
	values map[string][]byte
}

func (m *memoryWriter) Put(_ context.Context, key, _ string, data []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.values[key] = data
	return nil
}
func (m *memoryWriter) Delete(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.values, key)
	return nil
}
func TestConcurrentUploadsRespectQuota(t *testing.T) {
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
	owner := uuid.New()
	_, err = pool.Exec(ctx, `INSERT INTO users (id,username,password_hash,email) VALUES ($1,$2,'x',$3)`, owner, owner.String(), owner.String()+"@test.local")
	if err != nil {
		t.Fatal(err)
	}
	data := pngData(t)
	writer := &memoryWriter{values: map[string][]byte{}}
	svc := NewUploadService(NewPgOwnerTransactor(pool), writer, int64(len(data)*3/2))
	results := make([]error, 2)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, results[i] = svc.Execute(ctx, UploadInput{OwnerID: owner, ContentType: "image/png", Data: data})
		}(i)
	}
	close(start)
	wg.Wait()
	success, quota := 0, 0
	for _, err := range results {
		if err == nil {
			success++
			continue
		}
		if errors.Is(err, ErrQuotaExceeded) {
			quota++
			continue
		}
		t.Fatal(err)
	}
	if success != 1 || quota != 1 {
		t.Fatalf("success=%d quota=%d", success, quota)
	}
	var count int
	if err = pool.QueryRow(ctx, `SELECT COUNT(*) FROM attachments WHERE owner_id=$1`, owner).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("count=%d", count)
	}
}

func (m *memoryWriter) List(_ context.Context, prefix string) ([]storage.ObjectInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	items := []storage.ObjectInfo{}
	for key, data := range m.values {
		if strings.HasPrefix(key, prefix) {
			items = append(items, storage.ObjectInfo{Key: key, Size: int64(len(data)), LastModified: time.Now().Add(-48 * time.Hour)})
		}
	}
	return items, nil
}
func (m *memoryWriter) PresignGet(context.Context, string, time.Duration) (storage.SignedURL, error) {
	return storage.SignedURL{}, nil
}

type memoryStorage struct{ *memoryWriter }

func (m memoryStorage) Put(ctx context.Context, key, kind string, body io.Reader, _ int64) error {
	data, err := io.ReadAll(body)
	if err != nil {
		return err
	}
	return m.memoryWriter.Put(ctx, key, kind, data)
}

func TestSweepReconcilesAbandonedAndOrphans(t *testing.T) {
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
	owner := uuid.New()
	_, err = pool.Exec(ctx, `INSERT INTO users (id,username,password_hash,email) VALUES ($1,$2,'x',$3)`, owner, owner.String(), owner.String()+"@test.local")
	if err != nil {
		t.Fatal(err)
	}
	key := "u/test-sweep/" + uuid.NewString()
	orphan := "u/test-sweep/" + uuid.NewString()
	id := uuid.New()
	_, err = pool.Exec(ctx, `INSERT INTO attachments (id,owner_id,object_key,content_type,size_bytes,created_at) VALUES ($1,$2,$3,'image/png',42,now()-interval '25 hours')`, id, owner, key)
	if err != nil {
		t.Fatal(err)
	}
	writer := &memoryWriter{values: map[string][]byte{key: []byte("a"), orphan: []byte("b")}}
	NewCleaner(pool, memoryStorage{writer}).Sweep(ctx)
	var count int
	if err = pool.QueryRow(ctx, `SELECT COUNT(*) FROM attachments WHERE id=$1`, id).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 || len(writer.values) != 0 {
		t.Fatalf("rows=%d objects=%d", count, len(writer.values))
	}
}
