// Package storebridge adapts platform objectstore to media app ports.
package storebridge

import (
	"context"
	"io"
	"time"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/media/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/objectstore"
)

// Bridge wraps an objectstore.Store as media/app.Store.
type Bridge struct{ Inner objectstore.Store }

func (b Bridge) PresignPutURL(ctx context.Context, key, contentType string, size int64, ttl time.Duration) (app.PresignPut, error) {
	p, err := b.Inner.PresignPutURL(ctx, key, contentType, size, ttl)
	if err != nil {
		return app.PresignPut{}, err
	}
	return app.PresignPut{URL: p.URL, Headers: p.Headers, ExpiresAt: p.ExpiresAt}, nil
}

func (b Bridge) PresignGetURL(ctx context.Context, key string, ttl time.Duration) (app.PresignGet, error) {
	p, err := b.Inner.PresignGetURL(ctx, key, ttl)
	if err != nil {
		return app.PresignGet{}, err
	}
	return app.PresignGet{URL: p.URL, ExpiresAt: p.ExpiresAt}, nil
}

func (b Bridge) Head(ctx context.Context, key string) (bool, string, int64, error) {
	return b.Inner.Head(ctx, key)
}

func (b Bridge) Put(ctx context.Context, req app.PutRequest) error {
	return b.Inner.Put(ctx, objectstore.PutRequest{
		Key: req.Key, ContentType: req.ContentType, Body: req.Body, Size: req.Size,
	})
}

func (b Bridge) Get(ctx context.Context, key string) (io.ReadCloser, string, int64, error) {
	return b.Inner.Get(ctx, key)
}

func (b Bridge) Copy(ctx context.Context, from, to string) error {
	return b.Inner.Copy(ctx, from, to)
}

func (b Bridge) Delete(ctx context.Context, key string) error {
	return b.Inner.Delete(ctx, key)
}
