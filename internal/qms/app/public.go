package app

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/audit"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

// ScannedSite is the place encoded by a public QR token.
type ScannedSite struct {
	TenantID   uuid.UUID
	LabelID    uuid.UUID
	Path       scope.Path
	PlaceCode  string
	AssetID    uuid.UUID
	Active     bool
	Reportable bool
	AccessMode string
	StrictCode string
}

// ScanSite peeks a QR token without requiring X-Tenant.
type ScanSite interface {
	Peek(ctx context.Context, token string) (*ScannedSite, error)
}

// PublicPresignResult is what the anonymous client needs to PUT a photo.
type PublicPresignResult struct {
	ObjectKey   string
	ContentType string
	UploadURL   string
	Headers     map[string]string
	ExpiresAt   time.Time
}

// PublicUploader issues photo keys for QR-public reports (legacy permanent keys).
type PublicUploader interface {
	PresignPhoto(ctx context.Context, tenantID uuid.UUID, contentType string) (*PublicPresignResult, error)
}

// PhotoKeyGuard rejects non-photo keys on public submit.
type PhotoKeyGuard interface {
	CheckPhotoKey(tenantID uuid.UUID, objectKey string) error
}

// CreateFromQRCommand is the anonymous submit body (place comes from the token).
type CreateFromQRCommand struct {
	SessionToken string
	Description  string
	Severity     string
	Photos       []PhotoInput
	ClientIP     string
}

// EnablePublicReports wires token-bound anonymous intake (legacy). Prefer EnableHardenedPublic.
func (s *Issues) EnablePublicReports(scan ScanSite, uploads PublicUploader, photoKeys PhotoKeyGuard) *Issues {
	s.scan = scan
	s.publicUploads = uploads
	s.photoKeys = photoKeys
	return s
}

// PresignFromQRSession allocates a quarantine photo upload for a live session.
func (s *Issues) PresignFromQRSession(ctx context.Context, qrToken, sessionToken, contentType, clientIP string) (*PublicPresignResult, error) {
	if err := s.enforcePublicLimits(ctx, clientIP, qrToken); err != nil {
		return nil, err
	}
	sess, err := s.PeekReportSession(ctx, sessionToken, qrToken)
	if err != nil {
		return nil, err
	}
	site, err := s.requireReportSite(ctx, qrToken)
	if err != nil {
		return nil, err
	}
	if site.LabelID != sess.LabelID || site.TenantID != sess.TenantID {
		return nil, domain.ErrSessionInvalid
	}
	if s.tempUploads == nil {
		return nil, errStoreDisabled()
	}
	return s.tempUploads.PresignTemp(ctx, sess.TenantID, sess.ID, contentType, s.sessionCfg.UploadTTL)
}

// CreateFromQR opens an anonymous issue in pending_verification after consuming the session.
func (s *Issues) CreateFromQR(ctx context.Context, token string, cmd CreateFromQRCommand) (*domain.Issue, error) {
	if strings.TrimSpace(cmd.SessionToken) == "" {
		return nil, domain.ErrSessionRequired
	}
	if err := s.enforcePublicLimits(ctx, cmd.ClientIP, token); err != nil {
		return nil, err
	}
	sess, err := s.ConsumeReportSession(ctx, cmd.SessionToken, token)
	if err != nil {
		return nil, err
	}
	site, err := s.requireReportSite(ctx, token)
	if err != nil {
		return nil, err
	}
	if site.LabelID != sess.LabelID || site.TenantID != sess.TenantID {
		return nil, domain.ErrSessionInvalid
	}
	id, err := s.newID()
	if err != nil {
		return nil, err
	}
	var issue *domain.Issue
	err = s.tx.WithinTenantTx(ctx, site.TenantID, func(ctx context.Context) error {
		photos := make([]domain.Attachment, 0, len(cmd.Photos))
		for _, p := range cmd.Photos {
			key := strings.TrimSpace(p.ObjectKey)
			if s.tempUploads != nil {
				if err := s.tempUploads.CheckTempKey(site.TenantID, key); err != nil {
					return mapPhotoErr(err)
				}
				if err := s.tempUploads.EnsureTemp(ctx, site.TenantID, key, s.sessionCfg.MaxPhotoBytes); err != nil {
					return mapPhotoErr(err)
				}
			} else if s.photoKeys != nil {
				if err := s.photoKeys.CheckPhotoKey(site.TenantID, key); err != nil {
					return err
				}
				if s.objects != nil {
					if err := s.objects.EnsureUploaded(ctx, site.TenantID, key); err != nil {
						return err
					}
				}
			}
			aid, err := s.newID()
			if err != nil {
				return err
			}
			photos = append(photos, domain.Attachment{
				ID: aid, ObjectKey: key, ContentType: p.ContentType,
			})
		}
		recipients, err := s.routeRecipients(ctx, site.Path)
		if err != nil {
			return err
		}
		issue, err = domain.CreatePublicIssue(
			id, site.TenantID, site.LabelID,
			"", cmd.Description, cmd.Severity,
			site.Path, site.PlaceCode, site.AssetID,
			photos, recipients, s.now(),
		)
		if err != nil {
			return err
		}
		if err := s.store.Insert(ctx, issue); err != nil {
			return err
		}
		// Outbox opens only after quarantine promotion (worker).
		if s.log != nil {
			_ = s.log.Record(ctx, auditPublic(issue, s.now()))
		}
		return nil
	})
	return issue, err
}

// Legacy PresignFromQR without session — rejected when hardened mode is on.
func (s *Issues) PresignFromQR(ctx context.Context, token, contentType string) (*PublicPresignResult, error) {
	if s.tempUploads != nil || s.kv != nil {
		return nil, domain.ErrSessionRequired
	}
	site, err := s.requireReportSite(ctx, token)
	if err != nil {
		return nil, err
	}
	if s.publicUploads == nil {
		return nil, errStoreDisabled()
	}
	return s.publicUploads.PresignPhoto(ctx, site.TenantID, contentType)
}

func (s *Issues) requireReportSite(ctx context.Context, token string) (*ScannedSite, error) {
	if s.scan == nil {
		return nil, domain.ErrQRNotReportable
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, domain.ErrQRNotReportable
	}
	site, err := s.scan.Peek(ctx, token)
	if err != nil {
		return nil, err
	}
	if site == nil || !site.Active {
		return nil, domain.ErrQRRevoked
	}
	if !site.Reportable {
		return nil, domain.ErrQRNotReportable
	}
	return site, nil
}

func errStoreDisabled() error {
	return apperr.Conflict("media_store_disabled", "Object storage is not configured.")
}

func auditPublic(issue *domain.Issue, at time.Time) audit.Entry {
	return audit.Entry{
		At: at, Actor: audit.System(),
		Action: entityIssue + ".created", EntityType: entityIssue, EntityID: issue.ID,
		After: map[string]any{
			"status": issue.Status, "place_code": issue.PlaceCode,
			"source": issue.Source, "qr_label_id": issue.QRLabelID,
		},
	}
}

func mapPhotoErr(err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	if strings.Contains(msg, "exceeds maximum size") {
		return domain.ErrPhotoTooLarge
	}
	if strings.Contains(msg, "not an image") || strings.Contains(msg, "decode failed") {
		return domain.ErrPhotoNotImage
	}
	return err
}
