package app

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/audit"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

const entityReadyIssue = "qms_ready_issue"

// ReadyIssueStore keeps the ready issues of a company.
type ReadyIssueStore interface {
	Insert(ctx context.Context, issue *domain.ReadyIssue) error
	FindByID(ctx context.Context, id uuid.UUID) (*domain.ReadyIssue, error)
	LockByID(ctx context.Context, id uuid.UUID) (*domain.ReadyIssue, error)
	Update(ctx context.Context, issue *domain.ReadyIssue) error
	Delete(ctx context.Context, id uuid.UUID) error
	// List returns ready issues in the order they were entered; an empty item means all.
	List(ctx context.Context, item string, after uuid.UUID, limit int) ([]*domain.ReadyIssue, error)
}

// ReadyIssues manages the prepared problems behind the stickers. Changes need
// qms.issue.manage held company-wide: the lists apply to every tent.
type ReadyIssues struct {
	tx    Transactor
	store ReadyIssueStore
	log   audit.Recorder
	now   func() time.Time
}

func NewReadyIssues(tx Transactor, store ReadyIssueStore, log audit.Recorder, now func() time.Time) *ReadyIssues {
	return &ReadyIssues{tx: tx, store: store, log: log, now: now}
}

// ReadyIssueCommand is a new ready issue. A client that sends its own ID can
// safely send the command again after a lost answer.
type ReadyIssueCommand struct {
	ID       uuid.UUID
	Item     string
	Name     string
	NameAR   string
	Icon     string
	Severity string
}

func (s *ReadyIssues) Create(ctx context.Context, cmd ReadyIssueCommand) (*domain.ReadyIssue, error) {
	actor, err := readyManager(ctx)
	if err != nil {
		return nil, err
	}
	id := cmd.ID
	if id == uuid.Nil {
		if id, err = uuid.NewV7(); err != nil {
			return nil, err
		}
	}
	issue, err := domain.NewReadyIssue(id, actor.TenantID, actor.UserID, cmd.Item, cmd.Name, cmd.NameAR, cmd.Icon, cmd.Severity, s.now())
	if err != nil {
		return nil, err
	}
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		if err := s.store.Insert(ctx, issue); err != nil {
			return err
		}
		return s.record(ctx, actor, ".created", issue.ID, nil, readyRecord(issue), issue.CreatedAt)
	})
	if err != nil {
		return nil, err
	}
	return issue, nil
}

// List is open to every signed-in user of the company, as it is to whoever scans.
func (s *ReadyIssues) List(ctx context.Context, item string, after uuid.UUID, limit int) ([]*domain.ReadyIssue, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	var rows []*domain.ReadyIssue
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		rows, err = s.store.List(ctx, item, after, limit)
		return err
	})
	return rows, err
}

// Update changes the name, icon and severity; cmd.ID and cmd.Item are not used.
func (s *ReadyIssues) Update(ctx context.Context, id uuid.UUID, cmd ReadyIssueCommand) (*domain.ReadyIssue, error) {
	actor, err := readyManager(ctx)
	if err != nil {
		return nil, err
	}
	var issue *domain.ReadyIssue
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		if issue, err = s.store.LockByID(ctx, id); err != nil {
			return err
		}
		before := readyRecord(issue)
		if err := issue.Update(cmd.Name, cmd.NameAR, cmd.Icon, cmd.Severity, s.now()); err != nil {
			return err
		}
		if err := s.store.Update(ctx, issue); err != nil {
			return err
		}
		return s.record(ctx, actor, ".updated", id, before, readyRecord(issue), issue.UpdatedAt)
	})
	if err != nil {
		return nil, err
	}
	return issue, nil
}

// Delete removes a ready issue. Reports that were made with it keep their text.
func (s *ReadyIssues) Delete(ctx context.Context, id uuid.UUID) error {
	actor, err := readyManager(ctx)
	if err != nil {
		return err
	}
	return s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		issue, err := s.store.LockByID(ctx, id)
		if err != nil {
			return err
		}
		if err := s.store.Delete(ctx, id); err != nil {
			return err
		}
		return s.record(ctx, actor, ".deleted", id, readyRecord(issue), nil, s.now())
	})
}

func readyManager(ctx context.Context) (authz.Principal, error) {
	actor, err := caller(ctx)
	if err == nil && !actor.CanIn(authz.QMSIssueManage, scope.Path{}) {
		err = scope.ErrOutOfScope
	}
	return actor, err
}

func (s *ReadyIssues) record(ctx context.Context, actor authz.Principal, did string, id uuid.UUID, before, after map[string]any, at time.Time) error {
	return s.log.Record(ctx, audit.Entry{
		At: at.UTC(), Actor: audit.User(actor.UserID),
		Action: entityReadyIssue + did, EntityType: entityReadyIssue, EntityID: id, Before: before, After: after,
	})
}

func readyRecord(x *domain.ReadyIssue) map[string]any {
	return map[string]any{"item": x.Item, "name": x.Name, "name_ar": x.NameAR, "icon": x.Icon, "severity": x.Severity}
}
