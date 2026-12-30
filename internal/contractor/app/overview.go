package app

import (
	"context"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/contractor/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

// FileLinks signs links to look at a stored paper.
type FileLinks interface {
	Link(ctx context.Context, tenantID uuid.UUID, objectKey string) (string, error)
}

// WithFileLinks adds a link to every paper that is listed.
func (s *Service) WithFileLinks(links FileLinks) *Service {
	s.links = links
	return s
}

func (s *Service) linkPapers(ctx context.Context, docs []*domain.Document) error {
	if s.links == nil {
		return nil
	}
	for _, d := range docs {
		url, err := s.links.Link(ctx, d.TenantID, d.ObjectKey)
		if err != nil {
			return err
		}
		d.URL = url
	}
	return nil
}

// Overview lists all contractors with their numbers, for people of the company.
func (s *Service) Overview(ctx context.Context) ([]domain.Overview, error) {
	actor, err := s.staff(ctx)
	if err != nil {
		return nil, err
	}
	var out []domain.Overview
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		var err error
		out, err = s.analytics.Overview(ctx, s.now())
		return err
	})
	return out, err
}

// Scope tells where one contractor works and how far the handover is.
func (s *Service) Scope(ctx context.Context, contractorID uuid.UUID) (domain.Scope, error) {
	var out domain.Scope
	actor, err := caller(ctx)
	if err != nil {
		return out, err
	}
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		if err := s.requireReadable(ctx, actor, contractorID); err != nil {
			return err
		}
		if _, err := s.contractors.FindContractor(ctx, contractorID); err != nil {
			return err
		}
		var err error
		out, err = s.analytics.Scope(ctx, contractorID)
		return err
	})
	return out, err
}

// CampParts tells who holds which part of the tents of a camp. An unknown camp has none.
func (s *Service) CampParts(ctx context.Context, campID uuid.UUID) ([]domain.CampPart, error) {
	actor, err := s.staff(ctx)
	if err != nil {
		return nil, err
	}
	var out []domain.CampPart
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		var err error
		out, err = s.analytics.CampParts(ctx, campID)
		return err
	})
	return out, err
}

// staff lets people of the company in, not the contractors themselves.
func (s *Service) staff(ctx context.Context) (authz.Principal, error) {
	actor, err := caller(ctx)
	if err == nil && !actor.CanIn(authz.TopologyManage, scope.Path{}) && !actor.Can(authz.QMSIssueReadSubtree) {
		err = domain.ErrPortalForbidden
	}
	return actor, err
}
