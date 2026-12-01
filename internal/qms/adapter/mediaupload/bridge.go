// Package mediaupload adapts media Uploads for anonymous QR photo intake.
package mediaupload

import (
	"context"

	"github.com/google/uuid"

	mediaapp "github.com/omeryilmazbusiness/hajj-cc-be/internal/media/app"
	mediadomain "github.com/omeryilmazbusiness/hajj-cc-be/internal/media/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/app"
)

// Bridge wraps media uploads for the QMS public-report ports.
type Bridge struct{ Uploads *mediaapp.Uploads }

// PresignPhoto issues a tenant photo key without a staff principal.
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
