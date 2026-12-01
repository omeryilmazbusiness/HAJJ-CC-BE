// Package app holds media upload/download use cases.
package app

import (
	"context"
	"io"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/media/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
)

// PresignPut is a time-limited upload URL.
type PresignPut struct {
	URL       string
	Headers   map[string]string
	ExpiresAt time.Time
}

// PresignGet is a time-limited download URL.
type PresignGet struct {
	URL       string
	ExpiresAt time.Time
}

// PutRequest is a server-side object write.
type PutRequest struct {
	Key         string
	ContentType string
	Body        io.Reader
	Size        int64
}

// Store is the object-storage port for media use cases.
type Store interface {
	PresignPutURL(ctx context.Context, key, contentType string, ttl time.Duration) (PresignPut, error)
	PresignGetURL(ctx context.Context, key string, ttl time.Duration) (PresignGet, error)
	Head(ctx context.Context, key string) (exists bool, contentType string, size int64, err error)
	Put(ctx context.Context, req PutRequest) error
	Get(ctx context.Context, key string) (body io.ReadCloser, contentType string, size int64, err error)
	Delete(ctx context.Context, key string) error
}

// Uploads issues presigned URLs and validates object keys.
type Uploads struct {
	store       Store
	uploadTTL   time.Duration
	downloadTTL time.Duration
	now         func() time.Time
	newID       func() (uuid.UUID, error)
}

// NewUploads wires the media use cases. store may be nil only when the
// process deliberately runs without object storage (local tests).
func NewUploads(store Store, uploadTTL, downloadTTL time.Duration, now func() time.Time) *Uploads {
	if now == nil {
		now = time.Now
	}
	if uploadTTL <= 0 {
		uploadTTL = 15 * time.Minute
	}
	if downloadTTL <= 0 {
		downloadTTL = 15 * time.Minute
	}
	return &Uploads{
		store: store, uploadTTL: uploadTTL, downloadTTL: downloadTTL, now: now,
		newID: uuid.NewV7,
	}
}

// PresignUploadCommand asks for a place to put a file.
type PresignUploadCommand struct {
	Purpose     string
	Kind        string
	ContentType string
	TaskID      uuid.UUID
	UnitID      uuid.UUID
}

// PresignUploadResult is what the client needs to PUT the bytes, then attach
// the returned object_key on the domain endpoint (e.g. task evidence).
type PresignUploadResult struct {
	ObjectKey   string
	ObjectID    uuid.UUID
	Kind        string
	ContentType string
	UploadURL   string
	Headers     map[string]string
	ExpiresAt   time.Time
}

// PresignDownloadResult is a short-lived GET URL for one private object.
type PresignDownloadResult struct {
	ObjectKey string
	URL       string
	ExpiresAt time.Time
}

// PresignUpload allocates a server-owned key and returns a PUT URL.
func (s *Uploads) PresignUpload(ctx context.Context, cmd PresignUploadCommand) (*PresignUploadResult, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	if s.store == nil {
		return nil, domain.ErrStoreDisabled
	}
	purpose := strings.TrimSpace(cmd.Purpose)
	ct := domain.NormalizeContentType(cmd.ContentType)
	if !domain.ContentTypeAllowed(purpose, ct) {
		return nil, domain.ErrContentType.WithFields(map[string]string{
			"content_type": "not allowed for purpose " + purpose,
			"purpose":      "must be one of work_evidence, photo, document, qr_label, export",
		})
	}
	if err := requireUploadPermission(actor, purpose); err != nil {
		return nil, err
	}

	id, err := s.newID()
	if err != nil {
		return nil, err
	}
	now := s.now().UTC()
	kind := domain.KindForPurpose(purpose, cmd.Kind)
	var key string
	switch purpose {
	case domain.PurposeWorkEvidence:
		if cmd.TaskID == uuid.Nil || cmd.UnitID == uuid.Nil {
			return nil, domain.ErrUploadInvalid.WithFields(map[string]string{
				"task_id": "required for work_evidence",
				"unit_id": "required for work_evidence",
			})
		}
		key = domain.EvidenceKey(actor.TenantID, cmd.TaskID, cmd.UnitID, id, ct)
	case domain.PurposePhoto:
		key = domain.PhotoKey(actor.TenantID, id, ct, now)
	case domain.PurposeDocument:
		key = domain.DocumentKey(actor.TenantID, id, ct, now)
	case domain.PurposeQRLabel:
		key = domain.QRLabelKey(actor.TenantID, id)
	case domain.PurposeExport:
		key = domain.ExportKey(actor.TenantID, id, id.String()+domain.ExtensionFor(ct), now)
	default:
		return nil, domain.ErrUploadInvalid.WithFields(map[string]string{
			"purpose": "must be work_evidence, photo, document, qr_label or export",
		})
	}

	put, err := s.store.PresignPutURL(ctx, key, ct, s.uploadTTL)
	if err != nil {
		return nil, err
	}
	return &PresignUploadResult{
		ObjectKey: key, ObjectID: id, Kind: kind, ContentType: ct,
		UploadURL: put.URL, Headers: put.Headers, ExpiresAt: put.ExpiresAt,
	}, nil
}

// PresignDownload returns a GET URL for an object that belongs to the caller’s tenant.
func (s *Uploads) PresignDownload(ctx context.Context, objectKey string) (*PresignDownloadResult, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	if s.store == nil {
		return nil, domain.ErrStoreDisabled
	}
	objectKey = strings.TrimSpace(objectKey)
	if !domain.BelongsToTenant(objectKey, actor.TenantID) {
		return nil, domain.ErrObjectInvalid
	}
	get, err := s.store.PresignGetURL(ctx, objectKey, s.downloadTTL)
	if err != nil {
		return nil, err
	}
	return &PresignDownloadResult{ObjectKey: objectKey, URL: get.URL, ExpiresAt: get.ExpiresAt}, nil
}

// PresignPublicPhoto issues a photo PUT URL for an anonymous QR report.
// Caller must have already verified the QR token and tenant.
func (s *Uploads) PresignPublicPhoto(ctx context.Context, tenantID uuid.UUID, contentType string) (*PresignUploadResult, error) {
	if tenantID == uuid.Nil {
		return nil, domain.ErrUploadInvalid
	}
	if s.store == nil {
		return nil, domain.ErrStoreDisabled
	}
	ct := domain.NormalizeContentType(contentType)
	if !domain.ContentTypeAllowed(domain.PurposePhoto, ct) {
		return nil, domain.ErrContentType.WithFields(map[string]string{
			"content_type": "must be an image type (jpeg, png, webp, heic)",
			"purpose":      "photo",
		})
	}
	id, err := s.newID()
	if err != nil {
		return nil, err
	}
	now := s.now().UTC()
	key := domain.PhotoKey(tenantID, id, ct, now)
	put, err := s.store.PresignPutURL(ctx, key, ct, s.uploadTTL)
	if err != nil {
		return nil, err
	}
	return &PresignUploadResult{
		ObjectKey: key, ObjectID: id, Kind: domain.KindPhoto, ContentType: ct,
		UploadURL: put.URL, Headers: put.Headers, ExpiresAt: put.ExpiresAt,
	}, nil
}

// EnsureUploaded checks the object exists in the bucket (after the client PUT).
func (s *Uploads) EnsureUploaded(ctx context.Context, tenantID uuid.UUID, objectKey string) error {
	if s.store == nil {
		return nil
	}
	if !domain.BelongsToTenant(objectKey, tenantID) {
		return domain.ErrObjectInvalid
	}
	exists, _, _, err := s.store.Head(ctx, objectKey)
	if err != nil {
		return err
	}
	if !exists {
		return domain.ErrObjectMissing
	}
	return nil
}

func requireUploadPermission(actor authz.Principal, purpose string) error {
	switch purpose {
	case domain.PurposeWorkEvidence:
		if actor.Can(authz.TaskSubmitTest) || actor.Can(authz.MediaUpload) {
			return nil
		}
		return apperr.Forbidden("forbidden", "Missing permission task.submit_test or media.upload.")
	case domain.PurposePhoto, domain.PurposeDocument, domain.PurposeQRLabel, domain.PurposeExport:
		if actor.Can(authz.MediaUpload) || actor.Can(authz.TaskSubmitTest) || actor.Can(authz.TaskCreate) {
			return nil
		}
		return apperr.Forbidden("forbidden", "Missing permission media.upload.")
	default:
		return domain.ErrUploadInvalid
	}
}

func caller(ctx context.Context) (authz.Principal, error) {
	p, ok := authz.From(ctx)
	if !ok {
		return authz.Principal{}, apperr.Unauthenticated("invalid_token", "Authentication required.")
	}
	return p, nil
}
