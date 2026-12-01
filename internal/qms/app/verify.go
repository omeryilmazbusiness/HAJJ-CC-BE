package app

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/audit"
)

// MediaPromoter turns quarantine uploads into permanent photos.
//
// Promote returns an error wrapping domain.ErrMediaRejected when the upload can
// never become a valid photo. Any other error is treated as transient and the
// report is retried. Promote never deletes the quarantine object; Discard does,
// after the outcome is final.
type MediaPromoter interface {
	Promote(ctx context.Context, tenantID uuid.UUID, tempKey string) (permanentKey string, err error)
	Discard(ctx context.Context, tenantID uuid.UUID, objectKey string) error
}

// AttachmentRewriter persists promoted object keys on attachments.
type AttachmentRewriter interface {
	ReplaceObjectKey(ctx context.Context, attachmentID uuid.UUID, objectKey, contentType string) error
}

type verifyOutcome int

const (
	verifyNoop verifyOutcome = iota
	verifyPassed
	verifyRetry
	verifyRejected
)

// VerifyPending promotes one pending public report, or schedules a retry, or rejects it.
//
// Storage is written in a fixed order so no failure leaves an orphan behind:
//  1. Each quarantine object is promoted to a permanent key. Quarantine objects
//     stay in place, so a retry can run again.
//  2. The database commit records the new keys and opens the issue.
//  3. Only after that commit are the quarantine objects deleted.
//
// Any failure before step 2 deletes the permanent keys written in this attempt.
func (s *Issues) VerifyPending(ctx context.Context, tenantID, issueID uuid.UUID, promoter MediaPromoter, rewrite AttachmentRewriter) (*domain.Issue, error) {
	var (
		out      *domain.Issue
		outcome  verifyOutcome
		promoted []string // permanent keys written by this attempt
		temps    []string // every quarantine key the report references
	)
	now := s.now().UTC()
	err := s.tx.WithinTenantTx(ctx, tenantID, func(ctx context.Context) error {
		iss, err := s.store.FindByID(ctx, issueID)
		if err != nil {
			return err
		}
		out = iss
		if iss.Status != domain.StatusPendingVerification || !iss.VerifyDue(now) {
			return nil
		}
		for _, a := range iss.Attachments {
			temps = append(temps, a.ObjectKey)
		}

		perms := make([]string, len(iss.Attachments))
		var promoteErr error
		for i, a := range iss.Attachments {
			perm, err := promoter.Promote(ctx, tenantID, a.ObjectKey)
			if err != nil {
				promoteErr = err
				break
			}
			promoted = append(promoted, perm)
			perms[i] = perm
		}
		if promoteErr != nil {
			return s.rejectOrRetry(ctx, iss, promoteErr, now, &outcome)
		}

		for i := range iss.Attachments {
			iss.Attachments[i].ObjectKey = perms[i]
			iss.Attachments[i].ContentType = "image/jpeg"
			if rewrite != nil {
				if err := rewrite.ReplaceObjectKey(ctx, iss.Attachments[i].ID, perms[i], "image/jpeg"); err != nil {
					return err
				}
			}
		}
		if err := iss.PromoteVerified(now); err != nil {
			return err
		}
		iss.MarkClassificationManual()
		if err := s.store.Update(ctx, iss); err != nil {
			return err
		}
		if s.outbox != nil {
			_ = s.outbox.Insert(ctx, tenantID, domain.EventIssueOpened, map[string]any{
				"issue_id": iss.ID, "title": iss.Title, "severity": iss.Severity,
				"place_code": iss.PlaceCode, "source": iss.Source,
				"qr_label_id": iss.QRLabelID, "recipient_ids": recipientIDs(iss.Recipients),
			}, now)
		}
		if s.log != nil {
			_ = s.log.Record(ctx, audit.Entry{
				At: now, Actor: audit.System(),
				Action: entityIssue + ".verified", EntityType: entityIssue, EntityID: iss.ID,
				After: map[string]any{"status": iss.Status},
			})
		}
		outcome = verifyPassed
		out = iss
		return nil
	})

	// Cleanup runs on a context that survives cancellation of the request.
	cleanup := context.WithoutCancel(ctx)
	switch {
	case err != nil || outcome == verifyRetry:
		discard(cleanup, promoter, tenantID, promoted)
	case outcome == verifyRejected:
		discard(cleanup, promoter, tenantID, promoted)
		discard(cleanup, promoter, tenantID, temps)
	case outcome == verifyPassed:
		discard(cleanup, promoter, tenantID, temps)
	}
	return out, err
}

// rejectOrRetry decides, inside the transaction, whether a promotion failure is
// final. A rejected upload is final. A storage failure is retried until the attempt budget runs out.
func (s *Issues) rejectOrRetry(ctx context.Context, iss *domain.Issue, cause error, now time.Time, outcome *verifyOutcome) error {
	final := errors.Is(cause, domain.ErrMediaRejected) || iss.VerifyAttempts+1 >= domain.MaxVerifyAttempts
	if final {
		if err := iss.FailVerification(now); err != nil {
			return err
		}
		*outcome = verifyRejected
		if s.log != nil {
			_ = s.log.Record(ctx, audit.Entry{
				At: now, Actor: audit.System(),
				Action: entityIssue + ".verification_failed", EntityType: entityIssue, EntityID: iss.ID,
				After: map[string]any{"reason": verifyReason(cause), "attempts": iss.VerifyAttempts},
			})
		}
	} else {
		iss.RecordVerifyRetry(now)
		*outcome = verifyRetry
		slog.Default().Warn("qms verification will retry",
			slog.String("issue_id", iss.ID.String()), slog.Int("attempt", iss.VerifyAttempts),
			slog.String("error", cause.Error()))
	}
	return s.store.Update(ctx, iss)
}

func verifyReason(cause error) string {
	if errors.Is(cause, domain.ErrMediaRejected) {
		return "media_rejected"
	}
	return "attempts_exhausted"
}

func discard(ctx context.Context, promoter MediaPromoter, tenantID uuid.UUID, keys []string) {
	for _, k := range keys {
		if err := promoter.Discard(ctx, tenantID, k); err != nil {
			slog.Default().Warn("qms quarantine cleanup failed; lifecycle rule will reclaim it",
				slog.String("object_key", k), slog.String("error", err.Error()))
		}
	}
}
