package keyvalue

import (
	"context"
	"testing"
	"time"

	"github.com/Luzin7/vozzera-backend/internal/infra/keyvalue/kvtest"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

type idleRevocationHandler struct{}

func (idleRevocationHandler) Revoke(context.Context, uuid.UUID) error     { return nil }
func (idleRevocationHandler) RevokeUser(context.Context, uuid.UUID) error { return nil }
func (idleRevocationHandler) Resync(context.Context) error                { return nil }

func newSubscribeTestClient(t *testing.T) *redis.Client {
	t.Helper()
	opt, err := redis.ParseURL(kvtest.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	client := redis.NewClient(opt)
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func assertReturnsAfterCancel(t *testing.T, subscribe func(context.Context)) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		subscribe(ctx)
		close(done)
	}()
	time.Sleep(200 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Subscribe não retornou após cancelar o contexto")
	}
}

func TestUsersTotalSubscribeReturnsAfterContextCancel(t *testing.T) {
	client := newSubscribeTestClient(t)
	store := NewUsersTotalStore(client, "test:"+uuid.NewString(), time.Minute)
	assertReturnsAfterCancel(t, func(ctx context.Context) { store.Subscribe(ctx, &totalRecorder{}) })
}

func TestRevocationSubscribeReturnsAfterContextCancel(t *testing.T) {
	client := newSubscribeTestClient(t)
	bus := NewRevocationBus(client, "test:"+uuid.NewString())
	assertReturnsAfterCancel(t, func(ctx context.Context) { bus.Subscribe(ctx, idleRevocationHandler{}) })
}
