// Package app holds the use cases of the pilgrims' ratings.
package app

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/satisfaction/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

type transactor interface {
	WithinTenantTx(ctx context.Context, tenantID uuid.UUID, fn func(ctx context.Context) error) error
}

type store interface {
	// Open says whether the season of the camp takes ratings at this moment.
	Open(ctx context.Context, campID uuid.UUID, now time.Time) (bool, error)
	// Save keeps a rating, or changes it when the session has given one.
	Save(ctx context.Context, r *domain.Rating) error
	Summary(ctx context.Context, visible scope.Set, now time.Time) (*domain.Summary, error)
}

// Site is the place behind a scanned sticker.
type Site struct {
	TenantID uuid.UUID
	Path     scope.Path
}

// Scan knows the stickers and the sessions of whoever scans them. The bot
// check and the limits are part of opening a session.
type Scan interface {
	Site(ctx context.Context, token string) (Site, error)
	// Session returns the id of a session that is still open for this sticker.
	Session(ctx context.Context, sessionToken, token string) (uuid.UUID, error)
}

var errNoPrincipal = errors.New("satisfaction: no principal in the context")

// Service takes the ratings and adds them up.
type Service struct {
	tx    transactor
	store store
	scan  Scan
	now   func() time.Time
}

func NewService(tx transactor, s store, scan Scan, now func() time.Time) *Service {
	return &Service{tx: tx, store: s, scan: scan, now: now}
}

// Open says whether the page behind a sticker shall ask for a rating.
func (s *Service) Open(ctx context.Context, token string) (bool, error) {
	site, err := s.scan.Site(ctx, token)
	if err != nil || site.Path.CampID == uuid.Nil {
		return false, err
	}
	var open bool
	err = s.tx.WithinTenantTx(ctx, site.TenantID, func(ctx context.Context) error {
		open, err = s.store.Open(ctx, site.Path.CampID, s.now())
		return err
	})
	return open, err
}

// Rate keeps what a pilgrim thinks. While the session lasts, the same pilgrim
// can change it or say why.
func (s *Service) Rate(ctx context.Context, token, sessionToken string, score int, reasons []string) (*domain.Rating, error) {
	session, err := s.scan.Session(ctx, sessionToken, token)
	if err != nil {
		return nil, err
	}
	site, err := s.scan.Site(ctx, token)
	if err != nil {
		return nil, err
	}
	rating, err := domain.NewRating(session, site.TenantID, site.Path, score, reasons, s.now())
	if err != nil {
		return nil, err
	}
	err = s.tx.WithinTenantTx(ctx, site.TenantID, func(ctx context.Context) error {
		open, err := s.store.Open(ctx, site.Path.CampID, s.now())
		if err != nil {
			return err
		}
		if !open {
			return domain.ErrClosed
		}
		return s.store.Save(ctx, rating)
	})
	if err != nil {
		return nil, err
	}
	return rating, nil
}

// Summary adds up the ratings of the places whose issues the caller may read.
func (s *Service) Summary(ctx context.Context) (*domain.Summary, error) {
	actor, ok := authz.From(ctx)
	if !ok {
		return nil, errNoPrincipal
	}
	var out *domain.Summary
	err := s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		var err error
		out, err = s.store.Summary(ctx, actor.ScopeFor(authz.QMSIssueReadSubtree), s.now())
		return err
	})
	return out, err
}
