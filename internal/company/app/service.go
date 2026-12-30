// Package app holds the use cases of the company profile.
package app

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/company/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/audit"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

type transactor interface {
	WithinTenantTx(ctx context.Context, tenantID uuid.UUID, fn func(ctx context.Context) error) error
}

type store interface {
	// Find returns the profile, or the unsaved one.
	Find(ctx context.Context, tenantID uuid.UUID) (*domain.Profile, error)
	Save(ctx context.Context, tenantID uuid.UUID, p *domain.Profile) error
}

var errNoPrincipal = errors.New("company: no principal in the context")

// Service reads and changes the profile of the caller's company.
type Service struct {
	tx    transactor
	store store
	log   audit.Recorder
	now   func() time.Time
	// renamed is told when the company has a new name.
	renamed func(ctx context.Context)
}

func NewService(tx transactor, s store, log audit.Recorder, now func() time.Time, renamed func(ctx context.Context)) *Service {
	return &Service{tx: tx, store: s, log: log, now: now, renamed: renamed}
}

// Get is open to everybody who has signed in.
func (s *Service) Get(ctx context.Context) (*domain.Profile, error) {
	actor, ok := authz.From(ctx)
	if !ok {
		return nil, errNoPrincipal
	}
	var p *domain.Profile
	err := s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		var err error
		p, err = s.store.Find(ctx, actor.TenantID)
		return err
	})
	return p, err
}

// Update replaces the profile. It takes whoever manages the whole company.
func (s *Service) Update(ctx context.Context, next domain.Profile) (*domain.Profile, error) {
	actor, ok := authz.From(ctx)
	if !ok {
		return nil, errNoPrincipal
	}
	if !actor.CanIn(authz.TopologyManage, scope.Path{}) {
		return nil, scope.ErrOutOfScope
	}
	if err := next.Normalize(); err != nil {
		return nil, err
	}
	next.UpdatedBy, next.UpdatedAt = actor.UserID, s.now().UTC().Truncate(time.Microsecond)
	var before *domain.Profile
	err := s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		var err error
		if before, err = s.store.Find(ctx, actor.TenantID); err != nil {
			return err
		}
		if err := s.store.Save(ctx, actor.TenantID, &next); err != nil {
			return err
		}
		return s.log.Record(ctx, audit.Entry{
			At: next.UpdatedAt, Actor: audit.User(actor.UserID), Action: "company.updated",
			EntityType: "company", EntityID: actor.TenantID, Before: record(before), After: record(&next),
		})
	})
	if err != nil {
		return nil, err
	}
	if before.Name != next.Name {
		s.renamed(ctx)
	}
	return &next, nil
}

// record leaves the picture itself out of the log.
func record(p *domain.Profile) map[string]any {
	return map[string]any{
		"name": p.Name, "name_ar": p.NameAr, "registration_no": p.RegistrationNo, "vat_no": p.VATNo, "city": p.City,
		"phone_country": p.PhoneCountry, "phone": p.Phone, "has_logo": p.Logo != "",
		"issue_hours": map[string]int{"critical": p.Limits.Critical, "high": p.Limits.High, "medium": p.Limits.Medium, "low": p.Limits.Low}, "warn_percent": p.WarnPercent,
	}
}
