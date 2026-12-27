package ratelimit

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

// testLimiter runs the same checks against any implementation.
func testLimiter(t *testing.T, l Limiter, key string, advance func(time.Duration)) {
	ctx := context.Background()

	blocked, err := l.Blocked(ctx, key, 3)
	require.NoError(t, err)
	require.False(t, blocked, "unknown key is not blocked")

	for i := 0; i < 3; i++ {
		require.NoError(t, l.Hit(ctx, key, time.Second))
	}
	blocked, err = l.Blocked(ctx, key, 3)
	require.NoError(t, err)
	require.True(t, blocked, "blocked after reaching the limit")

	blocked, err = l.Blocked(ctx, key, 4)
	require.NoError(t, err)
	require.False(t, blocked, "a higher limit is not reached yet")

	require.NoError(t, l.Reset(ctx, key))
	blocked, err = l.Blocked(ctx, key, 1)
	require.NoError(t, err)
	require.False(t, blocked, "reset clears the count")

	require.NoError(t, l.Hit(ctx, key, time.Second))
	advance(1100 * time.Millisecond)
	blocked, err = l.Blocked(ctx, key, 1)
	require.NoError(t, err)
	require.False(t, blocked, "count expires with the window")
}

func TestMemoryLimiter(t *testing.T) {
	l := NewMemoryLimiter()
	clock := time.Now()
	l.now = func() time.Time { return clock }
	testLimiter(t, l, "user", func(d time.Duration) { clock = clock.Add(d) })
}

func TestRedisLimiter(t *testing.T) {
	addr := os.Getenv("REDIS_ADDRESS")
	if addr == "" {
		addr = "localhost:6379"
	}
	client := redis.NewClient(&redis.Options{Addr: addr})
	defer client.Close()
	if err := client.Ping(context.Background()).Err(); err != nil {
		t.Skipf("redis not reachable at %s: %v", addr, err)
	}

	key := "test:" + time.Now().Format(time.RFC3339Nano)
	testLimiter(t, NewRedisLimiter(client), key, time.Sleep)
}
