package app

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/audit"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/work/domain"
)

// SLAProfiles manages tenant SLA timing definitions. Changes need sla.manage
// held company-wide: profiles apply across the operation.
type SLAProfiles struct {
	base
	profiles slaStore
}

func NewSLAProfiles(tx Transactor, profiles slaStore, log audit.Recorder, now func() time.Time) *SLAProfiles {
	return &SLAProfiles{base: base{tx: tx, log: log, now: now}, profiles: profiles}
}

func (s *SLAProfiles) Create(ctx context.Context, id uuid.UUID, name string, warnAfter, breachAfter int, ladder []domain.EscalationStep) (*domain.SLAProfile, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	if err := requireCompany(actor, authz.SLAManage); err != nil {
		return nil, err
	}
	if id == uuid.Nil {
		if id, err = newID(); err != nil {
			return nil, err
		}
	}
	profile, err := domain.NewSLAProfile(id, actor.TenantID, name, warnAfter, breachAfter, ladder, s.now())
	if err != nil {
		return nil, err
	}
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		if err := s.profiles.Insert(ctx, profile); err != nil {
			return err
		}
		return s.record(ctx, actor, entitySLA, didCreate, profile.ID, nil, slaRecord(profile), nil)
	})
	if err != nil {
		return nil, err
	}
	return profile, nil
}

func (s *SLAProfiles) Update(ctx context.Context, id uuid.UUID, name string, warnAfter, breachAfter int, ladder []domain.EscalationStep) (*domain.SLAProfile, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	if err := requireCompany(actor, authz.SLAManage); err != nil {
		return nil, err
	}
	var profile *domain.SLAProfile
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		if profile, err = s.profiles.LockByID(ctx, id); err != nil {
			return err
		}
		before := slaRecord(profile)
		if err := profile.Update(name, warnAfter, breachAfter, ladder, s.now()); err != nil {
			return err
		}
		if err := s.profiles.Update(ctx, profile); err != nil {
			return err
		}
		return s.record(ctx, actor, entitySLA, didUpdate, id, before, slaRecord(profile), nil)
	})
	if err != nil {
		return nil, err
	}
	return profile, nil
}

func (s *SLAProfiles) Delete(ctx context.Context, id uuid.UUID) error {
	actor, err := caller(ctx)
	if err != nil {
		return err
	}
	if err := requireCompany(actor, authz.SLAManage); err != nil {
		return err
	}
	return s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		profile, err := s.profiles.LockByID(ctx, id)
		if err != nil {
			return err
		}
		if err := s.profiles.Delete(ctx, id); err != nil {
			return err
		}
		return s.record(ctx, actor, entitySLA, didDelete, id, slaRecord(profile), nil, nil)
	})
}

func (s *SLAProfiles) Get(ctx context.Context, id uuid.UUID) (*domain.SLAProfile, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	var profile *domain.SLAProfile
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		profile, err = s.profiles.FindByID(ctx, id)
		return err
	})
	return profile, err
}

func (s *SLAProfiles) List(ctx context.Context, in PageRequest) (Page[*domain.SLAProfile], error) {
	actor, err := caller(ctx)
	if err != nil {
		return Page[*domain.SLAProfile]{}, err
	}
	limit := in.size()
	var rows []*domain.SLAProfile
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		rows, err = s.profiles.List(ctx, in.After, limit+1)
		return err
	})
	if err != nil {
		return Page[*domain.SLAProfile]{}, err
	}
	return pageOf(rows, limit, func(p *domain.SLAProfile) uuid.UUID { return p.ID }), nil
}

func requireCompany(actor authz.Principal, perm authz.Permission) error {
	if !actor.CanIn(perm, scope.Path{}) {
		return scope.ErrOutOfScope
	}
	return nil
}

func slaRecord(p *domain.SLAProfile) map[string]any {
	return map[string]any{
		"name": p.Name, "warn_after_minutes": p.WarnAfterMinutes,
		"breach_after_minutes": p.BreachAfterMinutes, "escalation_ladder": p.EscalationLadder,
	}
}
