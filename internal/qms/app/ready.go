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
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	if !actor.CanIn(authz.QMSIssueManage, scope.Path{}) {
		return nil, scope.ErrOutOfScope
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
		return s.log.Record(ctx, audit.Entry{
			At: issue.CreatedAt, Actor: audit.User(actor.UserID),
			Action: entityReadyIssue + ".created", EntityType: entityReadyIssue, EntityID: issue.ID,
			After: map[string]any{
				"item": issue.Item, "name": issue.Name, "name_ar": issue.NameAR,
				"icon": issue.Icon, "severity": issue.Severity,
			},
		})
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
