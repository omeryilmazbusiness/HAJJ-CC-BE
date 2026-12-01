package app

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/audit"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

// ClassificationLog is the append-only classification history.
type ClassificationLog interface {
	Append(ctx context.Context, rec domain.ClassificationRecord) error
	List(ctx context.Context, issueID uuid.UUID) ([]domain.ClassificationRecord, error)
}

// WithClassificationLog enables the classification history. Without it,
// classifications still apply but the history is not kept.
func (s *Issues) WithClassificationLog(log ClassificationLog) *Issues {
	s.history = log
	return s
}

// ClassifyCommand is a person's category and severity for an issue.
type ClassifyCommand struct {
	Category string
	Severity string
	Note     string
}

// Classify records a person's category and severity. It is how a new issue is
// triaged, and how an earlier classification is corrected.
func (s *Issues) Classify(ctx context.Context, id uuid.UUID, cmd ClassifyCommand) (*domain.Issue, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	if !actor.Can(authz.QMSIssueManage) {
		return nil, apperr.Forbidden("forbidden", "Missing permission qms.issue.manage.")
	}
	now := s.now().UTC()
	var issue *domain.Issue
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		iss, err := s.store.FindByID(ctx, id)
		if err != nil {
			return err
		}
		if !actor.CanIn(authz.QMSIssueManage, iss.Path) && !isRecipient(actor.UserID, iss) {
			return scope.ErrOutOfScope
		}
		beforeState, beforeCategory, beforeSeverity := iss.Classification, iss.Category, iss.EffectiveSeverity()
		if err := iss.ApplyHumanClassification(cmd.Category, cmd.Severity, cmd.Note, now); err != nil {
			return err
		}
		if err := s.store.Update(ctx, iss); err != nil {
			return err
		}
		note := strings.TrimSpace(cmd.Note)
		if err := s.appendHistory(ctx, domain.ClassificationRecord{
			TenantID: actor.TenantID, IssueID: iss.ID, Source: domain.ClassSourceHuman,
			Category: iss.Category, Severity: iss.TriageSeverity, Note: note, ActorID: actor.UserID,
		}, now); err != nil {
			return err
		}
		if s.outbox != nil {
			_ = s.outbox.Insert(ctx, actor.TenantID, domain.EventIssueClassified, map[string]any{
				"issue_id": iss.ID, "state": iss.Classification, "category": iss.Category,
				"severity": iss.TriageSeverity, "by": actor.UserID,
			}, now)
		}
		if s.log != nil {
			details := map[string]any{"note": note}
			if beforeSeverity == domain.SeverityCritical && iss.TriageSeverity != domain.SeverityCritical {
				// Lowering a critical issue is the sensitive case; flag it for audit review.
				details["critical_lowered"] = true
			}
			_ = s.log.Record(ctx, audit.Entry{
				At: now, Actor: audit.User(actor.UserID),
				Action: entityIssue + ".classified", EntityType: entityIssue, EntityID: iss.ID,
				Before:  map[string]any{"state": beforeState, "category": beforeCategory, "severity": beforeSeverity},
				After:   map[string]any{"state": iss.Classification, "category": iss.Category, "severity": iss.TriageSeverity},
				Details: details,
			})
		}
		issue = iss
		return nil
	})
	return issue, err
}

// ClassificationHistory lists every classification of one issue, oldest first.
func (s *Issues) ClassificationHistory(ctx context.Context, id uuid.UUID) ([]domain.ClassificationRecord, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	var out []domain.ClassificationRecord
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		iss, err := s.store.FindByID(ctx, id)
		if err != nil {
			return err
		}
		if err := s.ensureReadable(actor, iss); err != nil {
			return err
		}
		if s.history == nil {
			return nil
		}
		out, err = s.history.List(ctx, id)
		return err
	})
	return out, err
}

func (s *Issues) appendHistory(ctx context.Context, rec domain.ClassificationRecord, at time.Time) error {
	if s.history == nil {
		return nil
	}
	id, err := s.newID()
	if err != nil {
		return err
	}
	rec.ID = id
	rec.CreatedAt = at
	return s.history.Append(ctx, rec)
}
