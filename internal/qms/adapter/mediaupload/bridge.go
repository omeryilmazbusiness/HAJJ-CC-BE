// Package mediaupload adapts media Uploads to the QMS quarantine and photo ports.
package mediaupload

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	mediaapp "github.com/omeryilmazbusiness/hajj-cc-be/internal/media/app"
	mediadomain "github.com/omeryilmazbusiness/hajj-cc-be/internal/media/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/domain"
)

// Bridge wraps media uploads for the QMS public-report and classification ports.
type Bridge struct{ Uploads *mediaapp.Uploads }

// PresignTemp issues a quarantine key bound to the report session.
func (b Bridge) PresignTemp(ctx context.Context, tenantID, sessionID uuid.UUID, contentType string, size int64, ttl time.Duration) (*app.PublicPresignResult, error) {
	out, err := b.Uploads.PresignTempPhoto(ctx, tenantID, sessionID, contentType, size, ttl)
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

// Promote re-encodes one quarantine upload into a permanent photo. Media
// rejections become domain.ErrMediaRejected; storage failures keep their own
// error, so the verifier retries them instead of rejecting the report.
func (b Bridge) Promote(ctx context.Context, tenantID uuid.UUID, tempKey string) (string, error) {
	key, err := b.Uploads.Promote(ctx, tenantID, tempKey, time.Time{})
	if err != nil {
		if isMediaRejection(err) {
			return "", errors.Join(domain.ErrMediaRejected, err)
		}
		return "", err
	}
	return key, nil
}

// Discard deletes a quarantine or permanent photo.
func (b Bridge) Discard(ctx context.Context, tenantID uuid.UUID, objectKey string) error {
	return b.Uploads.Discard(ctx, tenantID, objectKey)
}

// isMediaRejection reports whether the upload can never become a valid photo.
// A missing object is included: the client never finished the PUT, or the
// quarantine lifecycle rule removed it.
func isMediaRejection(err error) bool {
	return errors.Is(err, mediadomain.ErrObjectInvalid) || errors.Is(err, mediadomain.ErrObjectMissing)
}
