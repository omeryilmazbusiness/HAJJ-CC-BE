package app

import (
	"context"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/audit"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/domain"
)

// Contractors manages the thin contractor directory used by tent components.
type Contractors struct {
	base
	contractors contractorStore
	logos       LogoFiles
	warn        *slog.Logger
}

func NewContractors(tx Transactor, contractors contractorStore, log audit.Recorder, now func() time.Time) *Contractors {
	return &Contractors{base: base{tx: tx, log: log, now: now}, contractors: contractors}
}

func (s *Contractors) Create(ctx context.Context, name, status string) (*domain.Contractor, error) {
	return s.CreateWith(ctx, name, status, nil)
}

// CreateWith also runs with in the same transaction, for what other modules
// keep about the firm. When it fails, the contractor is not stored either.
func (s *Contractors) CreateWith(ctx context.Context, name, status string, with func(ctx context.Context, id uuid.UUID) error) (*domain.Contractor, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	if err := ensureManageable(actor, scope.Path{}, scope.ErrOutOfScope); err != nil {
		return nil, err
	}
	id, err := newID()
	if err != nil {
		return nil, err
	}
	contractor, err := domain.NewContractor(id, actor.TenantID, name, status, s.now())
	if err != nil {
		return nil, err
	}
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		if err := s.contractors.Insert(ctx, contractor); err != nil {
			return err
		}
		if err := s.record(ctx, actor, entityContractor, didCreate, id, nil, contractorRecord(contractor), nil); err != nil {
			return err
		}
		if with == nil {
			return nil
		}
		return with(ctx, id)
	})
	if err != nil {
		return nil, err
	}
	return contractor, nil
}

func (s *Contractors) Update(ctx context.Context, id uuid.UUID, name, status string) (*domain.Contractor, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	if err := ensureManageable(actor, scope.Path{}, scope.ErrOutOfScope); err != nil {
		return nil, err
	}
	var contractor *domain.Contractor
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		if contractor, err = s.contractors.LockByID(ctx, id); err != nil {
			return err
		}
		before := contractorRecord(contractor)
		if err := contractor.Update(name, status, s.now()); err != nil {
			return err
		}
		if err := s.contractors.Update(ctx, contractor); err != nil {
			return err
		}
		return s.record(ctx, actor, entityContractor, didUpdate, id, before, contractorRecord(contractor), nil)
	})
	if err != nil {
		return nil, err
	}
	return contractor, nil
}

func (s *Contractors) Delete(ctx context.Context, id uuid.UUID) error {
	actor, err := caller(ctx)
	if err != nil {
		return err
	}
	if err := ensureManageable(actor, scope.Path{}, scope.ErrOutOfScope); err != nil {
		return err
	}
	var contractor *domain.Contractor
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		if contractor, err = s.contractors.LockByID(ctx, id); err != nil {
			return err
		}
		if err := s.contractors.Delete(ctx, id); err != nil {
			return err
		}
		return s.record(ctx, actor, entityContractor, didDelete, id, contractorRecord(contractor), nil, nil)
	})
	if err != nil {
		return err
	}
	if contractor.LogoKey != "" {
		s.discardLogo(ctx, actor.TenantID, contractor.LogoKey)
	}
	return nil
}

func (s *Contractors) Get(ctx context.Context, id uuid.UUID) (*domain.Contractor, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	var contractor *domain.Contractor
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		contractor, err = s.contractors.FindByID(ctx, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return contractor, nil
}

func (s *Contractors) List(ctx context.Context, in PageRequest) (Page[*domain.Contractor], error) {
	var none Page[*domain.Contractor]
	actor, err := caller(ctx)
	if err != nil {
		return none, err
	}
	limit := in.size()
	var rows []*domain.Contractor
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		rows, err = s.contractors.List(ctx, ContractorFilter{After: in.After, Limit: limit + 1})
		return err
	})
	if err != nil {
		return none, err
	}
	var out Page[*domain.Contractor]
	if len(rows) > limit {
		rows = rows[:limit]
		out.Next = rows[limit-1].ID
	}
	out.Items = rows
	return out, nil
}

func contractorRecord(c *domain.Contractor) map[string]any {
	return map[string]any{"name": c.Name, "status": string(c.Status)}
}
