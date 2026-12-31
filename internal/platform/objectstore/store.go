// Package objectstore is the S3-compatible object storage adapter used for
// private media (photos, documents, QR labels, exports).
package objectstore

import (
	"context"
	"fmt"
	"io"
	"time"
)

// PutRequest describes a single object write.
type PutRequest struct {
	Key         string
	ContentType string
	Body        io.Reader
	Size        int64
}

// PresignPut describes a time-limited upload URL for a client PUT.
type PresignPut struct {
	URL       string
	Headers   map[string]string
	ExpiresAt time.Time
}

// PresignGet describes a time-limited download URL for a client GET.
type PresignGet struct {
	URL       string
	ExpiresAt time.Time
}

// Store is the port the media module talks to. Implementations must keep
// every object private: public buckets are not used.
type Store interface {
	// PresignPutURL returns a URL the browser or mobile app can PUT the
	// bytes to directly. The API never sees the file body.
	PresignPutURL(ctx context.Context, key, contentType string, size int64, ttl time.Duration) (PresignPut, error)
	// PresignGetURL returns a URL that downloads one object.
	PresignGetURL(ctx context.Context, key string, ttl time.Duration) (PresignGet, error)
	// Head reports whether an object exists and its content type / size.
	Head(ctx context.Context, key string) (exists bool, contentType string, size int64, err error)
	// Put writes an object from the API process (layout markers, server-side
	// exports). Prefer PresignPutURL for user uploads.
	Put(ctx context.Context, req PutRequest) error
	// Get opens an object for reading (quarantine verification).
	Get(ctx context.Context, key string) (body io.ReadCloser, contentType string, size int64, err error)
	// Delete removes one object. Missing keys are not an error.
	Copy(ctx context.Context, from, to string) error
	Delete(ctx context.Context, key string) error
}

// Config is the connection settings for an S3-compatible endpoint
// (Railway Buckets, MinIO, AWS S3).
type Config struct {
	Endpoint        string
	Region          string
	Bucket          string
	AccessKeyID     string
	SecretAccessKey string
	// PathStyle forces path-style URLs. Railway Buckets created recently use
	// virtual-hosted style (false).
	PathStyle bool
}

// Validate reports missing required fields.
func (c Config) Validate() error {
	switch {
	case c.Endpoint == "":
		return fmt.Errorf("object store endpoint is required")
	case c.Bucket == "":
		return fmt.Errorf("object store bucket is required")
	case c.AccessKeyID == "":
		return fmt.Errorf("object store access key is required")
	case c.SecretAccessKey == "":
		return fmt.Errorf("object store secret key is required")
	}
	return nil
}
