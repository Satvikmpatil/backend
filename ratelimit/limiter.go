// Package ratelimit counts attempts per key (for example failed logins per username)
// inside a time window. The window starts at the first attempt and the count resets
// when it ends, or when Reset is called.
package ratelimit

import (
	"context"
	"time"
)

type Limiter interface {
	// Blocked reports whether key has already used up its limit in the current window.
	Blocked(ctx context.Context, key string, limit int) (bool, error)
	// Hit records one attempt for key. The first attempt starts a window of the given length.
	Hit(ctx context.Context, key string, window time.Duration) error
	// Reset forgets all attempts for key.
	Reset(ctx context.Context, key string) error
}
