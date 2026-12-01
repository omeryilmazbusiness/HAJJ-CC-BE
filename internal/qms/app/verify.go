package app

import (
	"context"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/audit"
)

// MediaPromoter scrubs quarantine objects into permanent photo keys.
type MediaPromoter interface {
	ScrubAndPromote(ctx context.Context, tenantID uuid.UUID, tempKey string) (permanentKey string, err error)
}

// AttachmentRewriter persists promoted object keys on attachments.
type AttachmentRewriter interface {
	ReplaceObjectKey(ctx context.Context, attachmentID uuid.UUID, objectKey, contentType string) error
}

// ListPendingVerification returns issues waiting for media quarantine.
type PendingLister interface {
	ListPendingVerification(ctx context.Context, limit int) ([]*domain.Issue, error)
}

// VerifyPending promotes or rejects one public issue after media scrubbing.
func (s *Issues) VerifyPending(ctx context.Context, tenantID uuid.UUID, issueID uuid.UUID, promoter MediaPromoter, rewrite AttachmentRewriter) (*domain.Issue, error) {
	var out *domain.Issue
	err := s.tx.WithinTenantTx(ctx, tenantID, func(ctx context.Context) error {
		iss, err := s.store.FindByID(ctx, issueID)
		if err != nil {
			return err
		}
		if iss.Status != domain.StatusPendingVerification {
			out = iss
			return nil
		}
		ok := true
		for i := range iss.Attachments {
			a := &iss.Attachments[i]
			perm, err := promoter.ScrubAndPromote(ctx, tenantID, a.ObjectKey)
			if err != nil {
				ok = false
				break
			}
			a.ObjectKey = perm
			a.ContentType = "image/jpeg"
			if rewrite != nil {
				if err := rewrite.ReplaceObjectKey(ctx, a.ID, perm, "image/jpeg"); err != nil {
					return err
				}
			}
		}
		if !ok {
			if err := iss.FailVerification(s.now()); err != nil {
				return err
			}
			if err := s.store.Update(ctx, iss); err != nil {
				return err
			}
			out = iss
			return nil
		}
		if err := iss.PromoteVerified(s.now()); err != nil {
			return err
		}
		if err := s.store.Update(ctx, iss); err != nil {
			return err
		}
		if s.outbox != nil {
			_ = s.outbox.Insert(ctx, tenantID, domain.EventIssueOpened, map[string]any{
				"issue_id": iss.ID, "title": iss.Title, "severity": iss.Severity,
				"place_code": iss.PlaceCode, "source": iss.Source,
				"qr_label_id": iss.QRLabelID, "recipient_ids": recipientIDs(iss.Recipients),
			}, s.now())
		}
		if s.log != nil {
			_ = s.log.Record(ctx, audit.Entry{
				At: s.now(), Actor: audit.System(),
				Action: entityIssue + ".verified", EntityType: entityIssue, EntityID: iss.ID,
				After: map[string]any{"status": iss.Status},
			})
		}
		out = iss
		return nil
	})
	return out, err
}
