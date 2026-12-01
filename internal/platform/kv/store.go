// Package kv is a small key/value port used for one-time QR sessions and
// shared rate limits. Production uses Redis; tests and local-dev may use Memory.
package kv

import (
	"context"
	"errors"
	"time"
)

// ErrMiss means the key was absent or already consumed.
var ErrMiss = errors.New("kv: miss")

// Store is the shared-cache port.
type Store interface {
	// SetNX sets key only if absent. Returns false if the key already existed.
	SetNX(ctx context.Context, key, value string, ttl time.Duration) (bool, error)
	// Get returns the value or ErrMiss.
	Get(ctx context.Context, key string) (string, error)
	// GetDel atomically returns and deletes the value (one-time tokens).
	GetDel(ctx context.Context, key string) (string, error)
	// Incr bumps a counter and ensures TTL on first hit. Returns the new count.
	Incr(ctx context.Context, key string, ttl time.Duration) (int64, error)
	// Ping checks connectivity (no-op for Memory).
	Ping(ctx context.Context) error
	// Close releases resources.
	Close() error
}
