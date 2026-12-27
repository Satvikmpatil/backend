package ratelimit

import (
	"context"
	"errors"
	"time"

	"github.com/redis/go-redis/v9"
)

const keyPrefix = "ratelimit:"

// RedisLimiter keeps counters in Redis, so the limit holds across all server replicas.
type RedisLimiter struct {
	client *redis.Client
}

func NewRedisLimiter(client *redis.Client) *RedisLimiter {
	return &RedisLimiter{client: client}
}

func (l *RedisLimiter) Blocked(ctx context.Context, key string, limit int) (bool, error) {
	count, err := l.client.Get(ctx, keyPrefix+key).Int()
	if errors.Is(err, redis.Nil) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return count >= limit, nil
}

func (l *RedisLimiter) Hit(ctx context.Context, key string, window time.Duration) error {
	pipe := l.client.TxPipeline()
	pipe.Incr(ctx, keyPrefix+key)
	// NX: only the first attempt sets the expiry, so later attempts don't extend the window
	pipe.ExpireNX(ctx, keyPrefix+key, window)
	_, err := pipe.Exec(ctx)
	return err
}

func (l *RedisLimiter) Reset(ctx context.Context, key string) error {
	return l.client.Del(ctx, keyPrefix+key).Err()
}
