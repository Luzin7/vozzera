package keyvalue

import (
	"context"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

func TestUploadRateLimiter(t *testing.T) {
	url := os.Getenv("KV_TEST_URL")
	if url == "" {
		t.Skip("KV_TEST_URL não definido")
	}
	opt, err := redis.ParseURL(url)
	if err != nil {
		t.Fatal(err)
	}
	client := redis.NewClient(opt)
	defer client.Close()
	limiter := NewUploadRateLimiter(client, "test:"+uuid.NewString()+":")
	user := uuid.New()
	for i := 0; i < 30; i++ {
		allowed, err := limiter.Allow(context.Background(), user)
		if err != nil || !allowed {
			t.Fatalf("request %d allowed=%v err=%v", i, allowed, err)
		}
	}
	allowed, err := limiter.Allow(context.Background(), user)
	if err != nil || allowed {
		t.Fatalf("31st allowed=%v err=%v", allowed, err)
	}
	allowed, err = limiter.Allow(context.Background(), uuid.New())
	if err != nil || !allowed {
		t.Fatalf("other user allowed=%v err=%v", allowed, err)
	}
}
func TestUploadRateScriptRetryIsIdempotent(t *testing.T) {
	url := os.Getenv("KV_TEST_URL")
	if url == "" {
		t.Skip("KV_TEST_URL não definido")
	}
	opt, err := redis.ParseURL(url)
	if err != nil {
		t.Fatal(err)
	}
	client := redis.NewClient(opt)
	defer client.Close()
	prefix := "test:" + uuid.NewString()
	keys := []string{prefix + ":count", prefix + ":request"}
	for i := 0; i < 2; i++ {
		count, err := uploadRateScript.Run(context.Background(), client, keys).Int64()
		if err != nil || count != 1 {
			t.Fatalf("count=%d err=%v", count, err)
		}
	}
}
