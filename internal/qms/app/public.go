package app

import (
	"context"
	"errors"
	"path"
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

// CreateFromQRCommand is the anonymous submit body (place comes from the token).
type CreateFromQRCommand struct {
	// ID is chosen by the client, so that sending again after a lost answer is safe.
	ID           uuid.UUID
	SessionToken string
	ReadyIssueID uuid.UUID
	Item         string
	Description  string
	Severity     string
	Photos       []PhotoInput
	ClientIP     string
}

// PresignFromQRSession allocates a quarantine photo upload for a live session.
func (s *Issues) PresignFromQRSession(ctx context.Context, qrToken, sessionToken, contentType string, size int64, clientIP string) (*PublicPresignResult, error) {
	if _, err := s.enforcePublicLimits(ctx, clientIP, qrToken); err != nil {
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
	kind, most, files := "photo", s.sessionCfg.MaxPhotoBytes, int64(domain.MaxPublicPhotos)
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(contentType)), "video/") {
		kind, most, files = "video", domain.PublicMaxVideoBytes, domain.MaxPublicVideos
	}
	if size <= 0 {
		return nil, domain.ErrIssueInvalid.WithFields(map[string]string{"size": "must be the size of the file in bytes"})
	}
	if size > most {
		return nil, domain.ErrPhotoTooLarge
	}
	// One session is one report: no more links than a report can hold.
	n, err := s.kv.Incr(ctx, uploadsPrefix+sess.ID.String()+":"+kind, s.sessionCfg.TTL)
	if err != nil {
		return nil, err
	}
	if n > files {
		return nil, domain.ErrTooManyUploads
	}
	return s.tempUploads.PresignTemp(ctx, sess.TenantID, sess.ID, contentType, size, s.sessionCfg.UploadTTL)
}

// CreateFromQR opens an anonymous issue in pending_verification after consuming the session.
// Photos and videos must be quarantine keys; such a report is not routed until the
// worker has verified them. A ready issue without any is open at once, or counts
// as one more report of the open issue that says the same about the same sticker.
// The receipt never tells the sender about that, nor that a report is suspicious.
func (s *Issues) CreateFromQR(ctx context.Context, token string, cmd CreateFromQRCommand) (*domain.Issue, error) {
	if strings.TrimSpace(cmd.SessionToken) == "" {
		return nil, domain.ErrSessionRequired
	}
	if _, err := s.enforcePublicLimits(ctx, cmd.ClientIP, token); err != nil {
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
	if s.tempUploads == nil && len(cmd.Photos) > 0 {
		return nil, errStoreDisabled()
	}
	id := cmd.ID
	if id == uuid.Nil {
		if id, err = s.newID(); err != nil {
			return nil, err
		}
	}
	var issue *domain.Issue
	err = s.tx.WithinTenantTx(ctx, site.TenantID, func(ctx context.Context) error {
		report := domain.PublicReport{Item: cmd.Item, Description: cmd.Description, Severity: cmd.Severity}
		if cmd.ReadyIssueID != uuid.Nil {
			if s.ready == nil {
				return domain.ErrReadyIssueNotFound
			}
			ready, err := s.ready.FindByID(ctx, cmd.ReadyIssueID)
			if err != nil {
				return err
			}
			report.Ready = ready
		}
		for _, p := range cmd.Photos {
			key := strings.TrimSpace(p.ObjectKey)
			if err := s.tempUploads.CheckTempKey(site.TenantID, key); err != nil {
				return mapPhotoErr(err)
			}
			// The key was made here, so its ending says what may be behind it.
			media, most := domain.Attachment{ObjectKey: key, ContentType: mediaType(key)}, s.sessionCfg.MaxPhotoBytes
			if media.IsVideo() {
				most = domain.PublicMaxVideoBytes
			}
			if err := s.tempUploads.EnsureTemp(ctx, site.TenantID, key, most); err != nil {
				return mapPhotoErr(err)
			}
			if media.ID, err = s.newID(); err != nil {
				return err
			}
			report.Media = append(report.Media, media)
		}
		recipients, err := s.routeRecipients(ctx, site.Path)
		if err != nil {
			return err
		}
		issue, err = domain.CreatePublicIssue(
			id, site.TenantID, site.LabelID, report,
			site.Path, site.PlaceCode, site.AssetID,
			recipients, s.now(),
		)
		if err != nil {
			return err
		}
		if issue.Countable() {
			same, err := s.store.FindSame(ctx, issue)
			if err == nil {
				// Known already: one issue that counts who saw it, instead of a second one.
				r := domain.Report{ID: id, TenantID: site.TenantID, IssueID: same.ID, LabelID: site.LabelID, CreatedAt: issue.CreatedAt}
				return s.store.AddReport(ctx, r)
			}
			if !errors.Is(err, domain.ErrIssueNotFound) {
				return err
			}
		}
		if issue.Status == domain.StatusOpen {
			if err := s.screen(ctx, issue); err != nil {
				return err
			}
		}
		if err := s.store.Insert(ctx, issue); err != nil {
			return err
		}
		// Photos are verified first; only then the manager is notified.
		if issue.Status == domain.StatusOpen {
			s.announce(ctx, issue)
		}
		if s.log != nil {
			_ = s.log.Record(ctx, auditPublic(issue, s.now()))
		}
		return nil
	})
	return issue, err
}

// WithdrawFromQR takes back a report that was sent by mistake, shortly after it was sent.
func (s *Issues) WithdrawFromQR(ctx context.Context, token string, id uuid.UUID, clientIP string) error {
	if _, err := s.enforcePublicLimits(ctx, clientIP, token); err != nil {
		return err
	}
	site, err := s.requireReportSite(ctx, token)
	if err != nil {
		return err
	}
	return s.tx.WithinTenantTx(ctx, site.TenantID, func(ctx context.Context) error {
		report, err := s.store.FindReport(ctx, id)
		if err != nil {
			return err
		}
		issue, err := s.store.LockByID(ctx, report.IssueID)
		if err != nil {
			return err
		}
		if err := issue.CheckWithdraw(report, site.LabelID, s.now()); err != nil {
			return err
		}
		if issue.Reports > 1 {
			return s.store.DropReport(ctx, report)
		}
		if err := s.store.Delete(ctx, issue.ID); err != nil {
			return err
		}
		if s.log == nil {
			return nil
		}
		return s.log.Record(ctx, audit.Entry{
			At: s.now(), Actor: audit.System(),
			Action: entityIssue + ".withdrawn", EntityType: entityIssue, EntityID: issue.ID,
			Before: map[string]any{"title": issue.Title, "place_code": issue.PlaceCode, "status": issue.Status},
		})
	})
}

// ReadyFromQR lists the ready issues of the company whose sticker was scanned.
func (s *Issues) ReadyFromQR(ctx context.Context, token string) ([]*domain.ReadyIssue, error) {
	site, err := s.requireReportSite(ctx, token)
	if err != nil {
		return nil, err
	}
	var out []*domain.ReadyIssue
	err = s.tx.WithinTenantTx(ctx, site.TenantID, func(ctx context.Context) error {
		out, err = s.ready.List(ctx, "", uuid.Nil, maxReadyOnPage)
		return err
	})
	return out, err
}

// maxReadyOnPage is far above what one-tap buttons for some twenty things add up to.
const maxReadyOnPage = 1000

// announce tells the people responsible that an issue is open.
func (s *Issues) announce(ctx context.Context, issue *domain.Issue) {
	if s.outbox == nil {
		return
	}
	_ = s.outbox.Insert(ctx, issue.TenantID, domain.EventIssueOpened, map[string]any{
		"issue_id": issue.ID, "title": issue.Title, "severity": issue.Severity,
		"place_code": issue.PlaceCode, "source": issue.Source,
		"qr_label_id": issue.QRLabelID, "recipient_ids": recipientIDs(issue.Recipients),
	}, s.now())
}

func mediaType(key string) string {
	switch path.Ext(key) {
	case ".mp4":
		return "video/mp4"
	case ".mov":
		return "video/quicktime"
	case ".webm":
		return "video/webm"
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	}
	return "image/jpeg"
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
	if e, ok := apperr.As(err); ok {
		// Storage-level codes from media pass through unchanged; only the
		// size and content checks get QMS-specific wording.
		switch {
		case hasField(e, "object_key", "exceeds maximum size"):
			return domain.ErrPhotoTooLarge
		case hasField(e, "object_key", "not an image"), hasField(e, "object_key", "not a video"), hasField(e, "object_key", "decode failed"),
			hasField(e, "object_key", "dimensions out of range"):
			return domain.ErrPhotoNotImage
		}
	}
	return err
}

func hasField(e *apperr.Error, field, want string) bool {
	return e.Fields[field] == want
}
