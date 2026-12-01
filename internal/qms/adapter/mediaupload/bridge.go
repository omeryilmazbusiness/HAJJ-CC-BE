// Package mediaupload adapts media Uploads for anonymous QR photo intake.
package mediaupload

import (
	"context"
	"time"

	"github.com/google/uuid"

	mediaapp "github.com/omeryilmazbusiness/hajj-cc-be/internal/media/app"
	mediadomain "github.com/omeryilmazbusiness/hajj-cc-be/internal/media/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/app"
)

// Bridge wraps media uploads for the QMS public-report ports.
type Bridge struct{ Uploads *mediaapp.Uploads }

// PresignPhoto issues a tenant photo key without a staff principal (legacy).
func (b Bridge) PresignPhoto(ctx context.Context, tenantID uuid.UUID, contentType string) (*app.PublicPresignResult, error) {
	out, err := b.Uploads.PresignPublicPhoto(ctx, tenantID, contentType)
	if err != nil {
		return nil, err
	}
	return &app.PublicPresignResult{
		ObjectKey: out.ObjectKey, ContentType: out.ContentType,
		UploadURL: out.UploadURL, Headers: out.Headers, ExpiresAt: out.ExpiresAt,
	}, nil
}

// CheckPhotoKey rejects keys outside the tenant photo prefix.
func (b Bridge) CheckPhotoKey(tenantID uuid.UUID, objectKey string) error {
	return mediadomain.CheckPhotoKey(tenantID, objectKey)
}

// PresignTemp issues a quarantine key bound to the report session.
func (b Bridge) PresignTemp(ctx context.Context, tenantID, sessionID uuid.UUID, contentType string, ttl time.Duration) (*app.PublicPresignResult, error) {
	out, err := b.Uploads.PresignTempPhoto(ctx, tenantID, sessionID, contentType, ttl)
	if err != nil {
		return nil, err
	}
	return &app.PublicPresignResult{
		ObjectKey: out.ObjectKey, ContentType: out.ContentType,
		UploadURL: out.UploadURL, Headers: out.Headers, ExpiresAt: out.ExpiresAt,
	}, nil
}

// EnsureTemp validates HeadObject size for a quarantine key.
func (b Bridge) EnsureTemp(ctx context.Context, tenantID uuid.UUID, objectKey string, maxBytes int64) error {
	_, _, err := b.Uploads.EnsureTempUploaded(ctx, tenantID, objectKey, maxBytes)
	return err
}

// CheckTempKey enforces the media/temp prefix.
func (b Bridge) CheckTempKey(tenantID uuid.UUID, objectKey string) error {
	return mediadomain.CheckTempPhotoKey(tenantID, objectKey)
}

// ScrubAndPromote re-encodes quarantine media into a permanent photo key.
func (b Bridge) ScrubAndPromote(ctx context.Context, tenantID uuid.UUID, tempKey string) (string, error) {
	return b.Uploads.ScrubAndPromote(ctx, tenantID, tempKey, time.Time{})
}
