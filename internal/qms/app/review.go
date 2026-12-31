package app

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/audit"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

// ReviewCommand is what somebody says about a step, with the proof of the work.
type ReviewCommand struct {
	Note   string
	Photos []PhotoInput
}

func (s *Issues) Acknowledge(ctx context.Context, id uuid.UUID) (*domain.Issue, error) {
	return s.step(ctx, id, domain.EventIssueAcknowledged, func(_ context.Context, i *domain.Issue, entry uuid.UUID, by domain.Actor, now time.Time) error {
		if err := i.Acknowledge(now); err != nil {
			return err
		}
		i.Record(entry, domain.ActionAcknowledged, by, 0, "", now)
		return nil
	})
}

func (s *Issues) Start(ctx context.Context, id uuid.UUID) (*domain.Issue, error) {
	return s.step(ctx, id, "", func(_ context.Context, i *domain.Issue, entry uuid.UUID, by domain.Actor, now time.Time) error {
		if err := i.Start(now); err != nil {
			return err
		}
		i.Record(entry, domain.ActionStarted, by, 0, "", now)
		return nil
	})
}

func (s *Issues) Reject(ctx context.Context, id uuid.UUID) (*domain.Issue, error) {
	return s.step(ctx, id, domain.EventIssueRejected, func(_ context.Context, i *domain.Issue, entry uuid.UUID, by domain.Actor, now time.Time) error {
		if err := i.Reject(now); err != nil {
			return err
		}
		i.Record(entry, domain.ActionRejected, by, 0, "", now)
		return nil
	})
}

// Screen decides about suspicious reports, many at once: those that are accepted
// go to the people of the place, the others are rejected. It returns how many it
// decided; those that somebody else was faster with are left as they are.
func (s *Issues) Screen(ctx context.Context, ids []uuid.UUID, accept bool) (int, error) {
	done := 0
	for _, id := range ids {
		_, err := s.step(ctx, id, "", func(ctx context.Context, i *domain.Issue, entry uuid.UUID, by domain.Actor, now time.Time) error {
			if i.Status != domain.StatusSuspicious {
				return domain.ErrTransition
			}
			if !accept {
				i.Record(entry, domain.ActionRejected, by, 0, "", now)
				return i.Reject(now)
			}
			i.Record(entry, domain.ActionAccepted, by, 0, "", now)
			if err := i.Accept(now); err != nil {
				return err
			}
			s.announce(ctx, i)
			return nil
		})
		switch {
		case err == nil:
			done++
		case errors.Is(err, domain.ErrTransition), errors.Is(err, domain.ErrIssueNotFound):
		default:
			return done, err
		}
	}
	return done, nil
}

// Submit sends the finished work in for the review of the GPM.
func (s *Issues) Submit(ctx context.Context, id uuid.UUID, cmd ReviewCommand) (*domain.Issue, error) {
	return s.step(ctx, id, domain.EventIssueResolved, func(ctx context.Context, i *domain.Issue, entry uuid.UUID, by domain.Actor, now time.Time) error {
		media := make([]domain.Attachment, 0, len(cmd.Photos))
		for _, p := range cmd.Photos {
			aid, err := s.newID()
			if err != nil {
				return err
			}
			media = append(media, domain.Attachment{ID: aid, ObjectKey: p.ObjectKey, ContentType: p.ContentType})
		}
		if err := i.Submit(entry, by, cmd.Note, media, now); err != nil {
			return err
		}
		if s.objects == nil {
			return nil
		}
		for _, m := range media {
			if err := s.objects.EnsureUploaded(ctx, i.TenantID, m.ObjectKey); err != nil {
				return err
			}
		}
		return nil
	})
}

// Approve completes the work that was sent in.
func (s *Issues) Approve(ctx context.Context, id uuid.UUID, cmd ReviewCommand) (*domain.Issue, error) {
	return s.step(ctx, id, domain.EventIssueClosed, func(_ context.Context, i *domain.Issue, entry uuid.UUID, by domain.Actor, now time.Time) error {
		return i.Approve(entry, by, cmd.Note, now)
	})
}

// Return gives the issue back to the camp manager with an explanation or a solution.
func (s *Issues) Return(ctx context.Context, id uuid.UUID, cmd ReviewCommand) (*domain.Issue, error) {
	return s.step(ctx, id, domain.EventIssueReturned, func(_ context.Context, i *domain.Issue, entry uuid.UUID, by domain.Actor, now time.Time) error {
		return i.Return(entry, by, cmd.Note, now)
	})
}

// Block passes an issue that cannot be solved on to the next level above the
// caller. A level that nobody holds at the place is left out, so that no issue
// waits for a person who does not exist; the GPM always is the last.
func (s *Issues) Block(ctx context.Context, id uuid.UUID, cmd ReviewCommand) (*domain.Issue, error) {
	return s.step(ctx, id, domain.EventIssueBlocked, func(ctx context.Context, i *domain.Issue, entry uuid.UUID, by domain.Actor, now time.Time) error {
		if err := i.CheckBlock(by); err != nil {
			return err
		}
		for _, up := range domain.Chain {
			if up.Level >= by.Level {
				continue
			}
			ids, err := s.staff.ListHolders(ctx, up.Level, i.Path)
			if err != nil {
				return err
			}
			if len(ids) == 0 && up.Level != domain.LevelGPM {
				continue
			}
			recipients := make([]domain.Recipient, 0, len(ids))
			for _, u := range ids {
				recipients = append(recipients, domain.Recipient{UserID: u, Kind: up.Kind, CreatedAt: now.UTC()})
			}
			return i.Block(entry, by, cmd.Note, up.Level, recipients, now)
		}
		return domain.ErrTransition
	})
}

type stepFn func(ctx context.Context, i *domain.Issue, entry uuid.UUID, by domain.Actor, now time.Time) error

// step takes one step of an issue, on behalf of the caller, and keeps it in the log.
func (s *Issues) step(ctx context.Context, id uuid.UUID, event string, fn stepFn) (*domain.Issue, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	if !actor.Can(authz.QMSIssueManage) {
		return nil, apperr.Forbidden("forbidden", "Missing permission qms.issue.manage.")
	}
	entry, err := s.newID()
	if err != nil {
		return nil, err
	}
	var issue *domain.Issue
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		iss, err := s.store.LockByID(ctx, id)
		if err != nil {
			return err
		}
		if !actor.CanIn(authz.QMSIssueManage, iss.Path) && !isRecipient(actor.UserID, iss) {
			return scope.ErrOutOfScope
		}
		before, now := iss.Status, s.now()
		if err := fn(ctx, iss, entry, domain.Actor{UserID: actor.UserID, Level: levelAt(actor, iss.Path)}, now); err != nil {
			return err
		}
		if err := s.store.Update(ctx, iss); err != nil {
			return err
		}
		if event != "" && s.outbox != nil {
			if err := s.outbox.Insert(ctx, actor.TenantID, event, map[string]any{
				"issue_id": iss.ID, "status": iss.Status, "by": actor.UserID,
			}, now); err != nil {
				return err
			}
		}
		if s.log != nil {
			if err := s.log.Record(ctx, audit.Entry{
				At: now, Actor: audit.User(actor.UserID),
				Action: entityIssue + "." + iss.Log[len(iss.Log)-1].Action, EntityType: entityIssue, EntityID: iss.ID,
				Before: map[string]any{"status": before}, After: map[string]any{"status": iss.Status},
			}); err != nil {
				return err
			}
		}
		// Read again: the answer names who did it.
		if issue, err = s.store.FindByID(ctx, id); err != nil {
			return err
		}
		return s.link(ctx, issue)
	})
	return issue, err
}

// levelAt is how senior the caller is at a place. Whoever manages the issues of
// the whole company decides like the GPM, also when the company calls the role otherwise.
func levelAt(actor authz.Principal, path scope.Path) int {
	if actor.ScopeFor(authz.QMSIssueManage).Unrestricted() {
		return domain.LevelGPM
	}
	a, _ := actor.AuthorityIn(authz.QMSIssueManage, path)
	return max(a.Level, domain.LevelGPM+1)
}
