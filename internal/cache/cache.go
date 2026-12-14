package cache

import (
	"context"
	"time"
)

// Store backs distributed throttling, FSM dialog state, and short-lived caches.
type Store interface {
	// AllowRate implements fixed-window / burst rate limiting per key.
	// Returns (allowed, remaining, retryAfter, error).
	AllowRate(ctx context.Context, key string, limit int, window time.Duration) (bool, int, time.Duration, error)
	Get(ctx context.Context, key string) ([]byte, bool, error)
	Set(ctx context.Context, key string, value []byte, ttl time.Duration) error
	Delete(ctx context.Context, key string) error
	Ping(ctx context.Context) error
	Close() error
}
