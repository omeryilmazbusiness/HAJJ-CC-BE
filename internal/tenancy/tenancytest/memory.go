// Package tenancytest provides an in-memory stand-in for the tenant store, so
// that use-case and HTTP tests run without a database.
package tenancytest

import (
	"bytes"
	"context"
	"slices"
	"sync"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/tenancy/domain"
)

// Repository mirrors the behaviour of the PostgreSQL repository that the use
// cases rely on: unique slugs, not-found errors and id-ordered listing.
type Repository struct {
	mu          sync.Mutex
	tenants     map[uuid.UUID]domain.Snapshot
	slugLookups int
}

func NewRepository() *Repository {
	return &Repository{tenants: map[uuid.UUID]domain.Snapshot{}}
}

func (r *Repository) Insert(_ context.Context, t *domain.Tenant) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := t.Snapshot()
	for _, existing := range r.tenants {
		if existing.Slug == s.Slug {
			return domain.ErrSlugTaken
		}
	}
	r.tenants[s.ID] = s
	return nil
}

func (r *Repository) FindByID(_ context.Context, id uuid.UUID) (*domain.Tenant, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.tenants[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return domain.Rehydrate(s), nil
}

func (r *Repository) LockByID(ctx context.Context, id uuid.UUID) (*domain.Tenant, error) {
	return r.FindByID(ctx, id)
}

func (r *Repository) FindBySlug(_ context.Context, slug domain.Slug) (*domain.Tenant, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.slugLookups++
	for _, s := range r.tenants {
		if s.Slug == slug {
			return domain.Rehydrate(s), nil
		}
	}
	return nil, domain.ErrNotFound
}

func (r *Repository) Update(_ context.Context, t *domain.Tenant) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := t.Snapshot()
	if _, ok := r.tenants[s.ID]; !ok {
		return domain.ErrNotFound
	}
	r.tenants[s.ID] = s
	return nil
}

func (r *Repository) List(_ context.Context, after uuid.UUID, limit int) ([]*domain.Tenant, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var page []domain.Snapshot
	for _, s := range r.tenants {
		if bytes.Compare(s.ID[:], after[:]) > 0 {
			page = append(page, s)
		}
	}
	slices.SortFunc(page, func(a, b domain.Snapshot) int { return bytes.Compare(a.ID[:], b.ID[:]) })
	if len(page) > limit {
		page = page[:limit]
	}
	tenants := make([]*domain.Tenant, 0, len(page))
	for _, s := range page {
		tenants = append(tenants, domain.Rehydrate(s))
	}
	return tenants, nil
}

// WithinTx runs fn directly: a single in-memory map needs no transaction.
func (r *Repository) WithinTx(ctx context.Context, fn func(ctx context.Context) error) error {
	return fn(ctx)
}

// SlugLookups reports how many times FindBySlug reached the store.
func (r *Repository) SlugLookups() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.slugLookups
}
