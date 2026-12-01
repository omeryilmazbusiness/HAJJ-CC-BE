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

// PublicUploader issues photo keys for QR-public reports.
type PublicUploader interface {
	PresignPhoto(ctx context.Context, tenantID uuid.UUID, contentType string) (*PublicPresignResult, error)
}

// PhotoKeyGuard rejects non-photo keys on public submit.
type PhotoKeyGuard interface {
	CheckPhotoKey(tenantID uuid.UUID, objectKey string) error
}

// CreateFromQRCommand is the anonymous submit body (place comes from the token).
type CreateFromQRCommand struct {
	Description string
	Severity    string
	Photos      []PhotoInput
}

// EnablePublicReports wires token-bound anonymous intake. Safe to call once from main.
func (s *Issues) EnablePublicReports(scan ScanSite, uploads PublicUploader, photoKeys PhotoKeyGuard) *Issues {
	s.scan = scan
	s.publicUploads = uploads
	s.photoKeys = photoKeys
	return s
}

// PresignFromQR allocates a photo upload for an active, reportable QR token.
func (s *Issues) PresignFromQR(ctx context.Context, token, contentType string) (*PublicPresignResult, error) {
	site, err := s.requireReportSite(ctx, token)
	if err != nil {
		return nil, err
	}
	if s.publicUploads == nil {
		return nil, errStoreDisabled()
	}
	return s.publicUploads.PresignPhoto(ctx, site.TenantID, contentType)
}

// CreateFromQR opens an anonymous issue bound to the scanned place.
func (s *Issues) CreateFromQR(ctx context.Context, token string, cmd CreateFromQRCommand) (*domain.Issue, error) {
	site, err := s.requireReportSite(ctx, token)
	if err != nil {
		return nil, err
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
			if s.photoKeys != nil {
				if err := s.photoKeys.CheckPhotoKey(site.TenantID, key); err != nil {
					return err
				}
			}
			if s.objects != nil {
				if err := s.objects.EnsureUploaded(ctx, site.TenantID, key); err != nil {
					return err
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
		if s.outbox != nil {
			_ = s.outbox.Insert(ctx, site.TenantID, domain.EventIssueOpened, map[string]any{
				"issue_id": issue.ID, "title": issue.Title, "severity": issue.Severity,
				"place_code": issue.PlaceCode, "source": issue.Source,
				"qr_label_id": issue.QRLabelID, "recipient_ids": recipientIDs(recipients),
			}, s.now())
		}
		if s.log != nil {
			_ = s.log.Record(ctx, auditPublic(issue, s.now()))
		}
		return nil
	})
	return issue, err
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
