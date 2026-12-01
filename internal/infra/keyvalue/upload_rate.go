package keyvalue

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

var uploadRateScript = redis.NewScript(`
local prior = redis.call('GET', KEYS[2])
if prior then return tonumber(prior) end
local count = redis.call('INCR', KEYS[1])
if count == 1 then redis.call('EXPIRE', KEYS[1], 60) end
redis.call('SET', KEYS[2], count, 'EX', 60)
return count
`)

type UploadRateLimiter struct {
	client *redis.Client
	prefix string
}

func NewUploadRateLimiter(client *redis.Client, prefix string) *UploadRateLimiter {
	return &UploadRateLimiter{client: client, prefix: prefix}
}
func (l *UploadRateLimiter) Allow(ctx context.Context, user uuid.UUID) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	prefix := l.prefix + "upload-rate:" + user.String() + ":"
	count, err := uploadRateScript.Run(ctx, l.client, []string{prefix + "count", prefix + uuid.NewString()}).Int64()
	if err != nil {
		return false, err
	}
	return count <= 30, nil
}
