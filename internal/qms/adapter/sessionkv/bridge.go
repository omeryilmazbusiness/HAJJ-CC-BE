// Package sessionkv adapts platform/kv to the QMS OneTimeStore port.
package sessionkv

import (
	"context"
	"errors"
	"time"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/kv"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/app"
)

// Bridge wraps a kv.Store.
type Bridge struct{ Store kv.Store }

func (b Bridge) SetNX(ctx context.Context, key, value string, ttl time.Duration) (bool, error) {
	return b.Store.SetNX(ctx, key, value, ttl)
}

func (b Bridge) Get(ctx context.Context, key string) (string, error) {
	v, err := b.Store.Get(ctx, key)
	if errors.Is(err, kv.ErrMiss) {
		return "", app.ErrKVMiss
	}
	return v, err
}

func (b Bridge) GetDel(ctx context.Context, key string) (string, error) {
	v, err := b.Store.GetDel(ctx, key)
	if errors.Is(err, kv.ErrMiss) {
		return "", app.ErrKVMiss
	}
	return v, err
}

func (b Bridge) Incr(ctx context.Context, key string, ttl time.Duration) (int64, error) {
	return b.Store.Incr(ctx, key, ttl)
}
