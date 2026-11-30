package app

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/tenancy/domain"
)

type slugFinder interface {
	// FindBySlug returns the tenant, or domain.ErrNotFound.
	FindBySlug(ctx context.Context, slug domain.Slug) (*domain.Tenant, error)
}

// ResolveTenant turns the identifier a request arrived with (a subdomain or a
// header value) into the tenant to serve it for.
type ResolveTenant struct {
	tenants slugFinder
}

func NewResolveTenant(tenants slugFinder) *ResolveTenant {
	return &ResolveTenant{tenants: tenants}
}

// Execute returns the tenant only if it may be served. Malformed identifiers
// are reported as not found: callers learn nothing about slug rules.
func (uc *ResolveTenant) Execute(ctx context.Context, identifier string) (*domain.Tenant, error) {
	slug, err := domain.ParseSlug(strings.ToLower(strings.TrimSpace(identifier)))
	if err != nil {
		return nil, domain.ErrNotFound
	}
	tenant, err := uc.tenants.FindBySlug(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := tenant.EnsureServable(); err != nil {
		return nil, err
	}
	return tenant, nil
}

// CachingSlugFinder decorates a slugFinder with a small in-process cache, so
// that resolving the tenant does not cost a query on every request.
//
// A status change made through this process is visible at once (see
// Invalidate); other API instances catch up within the TTL. Only hits are
// cached, so unknown slugs cannot grow the cache: it is bounded by the number
// of tenants.
type CachingSlugFinder struct {
	inner slugFinder
	ttl   time.Duration
	now   func() time.Time

	mu      sync.RWMutex
	entries map[domain.Slug]cacheEntry
}

type cacheEntry struct {
	tenant  domain.Snapshot
	expires time.Time
}

// NewCachingSlugFinder wraps inner. A ttl of zero disables caching.
func NewCachingSlugFinder(inner slugFinder, ttl time.Duration, now func() time.Time) *CachingSlugFinder {
	return &CachingSlugFinder{inner: inner, ttl: ttl, now: now, entries: map[domain.Slug]cacheEntry{}}
}

func (c *CachingSlugFinder) FindBySlug(ctx context.Context, slug domain.Slug) (*domain.Tenant, error) {
	if c.ttl <= 0 {
		return c.inner.FindBySlug(ctx, slug)
	}

	c.mu.RLock()
	entry, hit := c.entries[slug]
	c.mu.RUnlock()
	if hit && c.now().Before(entry.expires) {
		// A fresh aggregate per caller: cached state must not be mutable.
		return domain.Rehydrate(entry.tenant), nil
	}

	tenant, err := c.inner.FindBySlug(ctx, slug)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.entries[slug] = cacheEntry{tenant: tenant.Snapshot(), expires: c.now().Add(c.ttl)}
	c.mu.Unlock()
	return tenant, nil
}

// Invalidate forgets the cached tenant for slug.
func (c *CachingSlugFinder) Invalidate(slug domain.Slug) {
	c.mu.Lock()
	delete(c.entries, slug)
	c.mu.Unlock()
}
