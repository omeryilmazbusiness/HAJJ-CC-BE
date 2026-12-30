package app

import (
	"context"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/domain"
)

// LogoFiles keeps the logos themselves; a contractor only knows the key.
type LogoFiles interface {
	// SaveLogo checks the picture, makes the logo out of it and returns the
	// key it stands under.
	SaveLogo(ctx context.Context, tenantID, contractorID uuid.UUID, picture []byte) (string, error)
	// DeleteLogo is no error for a logo that is gone already.
	DeleteLogo(ctx context.Context, tenantID uuid.UUID, key string) error
}

// WithLogos says where the logos are kept.
func (s *Contractors) WithLogos(files LogoFiles, warn *slog.Logger) *Contractors {
	s.logos, s.warn = files, warn
	return s
}

// SetLogo replaces the logo of a contractor.
func (s *Contractors) SetLogo(ctx context.Context, id uuid.UUID, picture []byte) (*domain.Contractor, error) {
	actor, err := logoKeeper(ctx)
	if err != nil {
		return nil, err
	}
	// Asked before any work on the picture.
	if _, err := s.Get(ctx, id); err != nil {
		return nil, err
	}
	key, err := s.logos.SaveLogo(ctx, actor.TenantID, id, picture)
	if err != nil {
		return nil, err
	}
	var (
		contractor *domain.Contractor
		previous   string
	)
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		if contractor, err = s.contractors.LockByID(ctx, id); err != nil {
			return err
		}
		previous = contractor.ReplaceLogo(key, s.now())
		if err := s.contractors.UpdateLogo(ctx, contractor); err != nil {
			return err
		}
		return s.record(ctx, actor, entityContractor, didSetLogo, id, nil, nil, nil)
	})
	if err != nil {
		s.discardLogo(ctx, actor.TenantID, key)
		return nil, err
	}
	if previous != "" {
		s.discardLogo(ctx, actor.TenantID, previous)
	}
	return contractor, nil
}

// RemoveLogo takes the logo of a contractor away. Without one there is
// nothing to do.
func (s *Contractors) RemoveLogo(ctx context.Context, id uuid.UUID) error {
	actor, err := logoKeeper(ctx)
	if err != nil {
		return err
	}
	return s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		contractor, err := s.contractors.LockByID(ctx, id)
		if err != nil {
			return err
		}
		previous := contractor.ReplaceLogo("", s.now())
		if previous == "" {
			return nil
		}
		// The file goes first: should the rest fail, the request can simply
		// be repeated.
		if err := s.logos.DeleteLogo(ctx, actor.TenantID, previous); err != nil {
			return err
		}
		if err := s.contractors.UpdateLogo(ctx, contractor); err != nil {
			return err
		}
		return s.record(ctx, actor, entityContractor, didDropLogo, id, nil, nil, nil)
	})
}

// logoKeeper is the caller, if they may change contractors: those belong to
// the whole company.
func logoKeeper(ctx context.Context) (authz.Principal, error) {
	actor, err := caller(ctx)
	if err != nil {
		return authz.Principal{}, err
	}
	return actor, ensureManageable(actor, scope.Path{}, scope.ErrOutOfScope)
}

// discardLogo deletes a logo that nobody points at any more. It is no reason
// to fail the request, which is done.
func (s *Contractors) discardLogo(ctx context.Context, tenantID uuid.UUID, key string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := s.logos.DeleteLogo(ctx, tenantID, key); err != nil {
		s.warn.WarnContext(ctx, "a logo stays in the storage", slog.String("object_key", key), slog.String("error", err.Error()))
	}
}
