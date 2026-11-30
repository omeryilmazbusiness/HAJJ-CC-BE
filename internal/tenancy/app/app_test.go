package app_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/tenancy/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/tenancy/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/tenancy/tenancytest"
)

var ctx = context.Background()

// clock is a manually advanced time source.
type clock struct{ t time.Time }

func (c *clock) Now() time.Time          { return c.t }
func (c *clock) Advance(d time.Duration) { c.t = c.t.Add(d) }

func newClock() *clock { return &clock{t: time.Date(2026, 5, 20, 6, 0, 0, 0, time.UTC)} }

var admin = app.AdminCommand{FullName: "Aisha Admin", Email: "admin@example.com"}

func provisioner(repo *tenancytest.Repository, admins *tenancytest.Admins) *app.ProvisionTenant {
	return app.NewProvisionTenant(repo, repo, admins, time.Now)
}

func provision(t *testing.T, repo *tenancytest.Repository, slug string) *domain.Tenant {
	t.Helper()
	provisioned, err := provisioner(repo, &tenancytest.Admins{}).Execute(ctx, app.ProvisionTenantCommand{
		Slug: slug, Name: "Tenant " + slug, Locale: "en", Timezone: "Asia/Riyadh", Admin: admin,
	})
	if err != nil {
		t.Fatalf("provision %s: %v", slug, err)
	}
	return provisioned.Tenant
}

func TestProvisionTenant(t *testing.T) {
	repo := tenancytest.NewRepository()
	tenant := provision(t, repo, "acme")

	stored, err := repo.FindByID(ctx, tenant.ID())
	if err != nil {
		t.Fatalf("provisioned tenant was not stored: %v", err)
	}
	if stored.Snapshot() != tenant.Snapshot() {
		t.Errorf("stored %+v, returned %+v", stored.Snapshot(), tenant.Snapshot())
	}
	if tenant.ID().Version() != 7 {
		t.Errorf("tenant id is UUIDv%d, want v7", tenant.ID().Version())
	}

	admins := &tenancytest.Admins{}
	_, err = provisioner(repo, admins).Execute(ctx, app.ProvisionTenantCommand{
		Slug: "acme", Name: "Another Acme", Locale: "ar", Timezone: "Asia/Riyadh", Admin: admin,
	})
	if !errors.Is(err, domain.ErrSlugTaken) {
		t.Errorf("duplicate slug: got %v, want ErrSlugTaken", err)
	}

	_, err = provisioner(repo, admins).Execute(ctx, app.ProvisionTenantCommand{Slug: "x", Admin: admin})
	if !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("invalid command: got %v, want ErrInvalid", err)
	}
	if n := admins.Total(); n != 0 {
		t.Errorf("%d administrators were created for tenants that were refused", n)
	}
}

func TestProvisionTenantCreatesItsFirstAdministrator(t *testing.T) {
	repo := tenancytest.NewRepository()
	admins := &tenancytest.Admins{}

	provisioned, err := provisioner(repo, admins).Execute(ctx, app.ProvisionTenantCommand{
		Slug: "acme", Name: "Acme", Locale: "en", Timezone: "Asia/Riyadh", Admin: admin,
	})
	if err != nil {
		t.Fatalf("provision: %v", err)
	}
	if provisioned.Admin.UserID == uuid.Nil || provisioned.Admin.TemporaryPassword == "" {
		t.Errorf("no administrator account was returned: %+v", provisioned.Admin)
	}
	if n := admins.CreatedFor(provisioned.Tenant.ID()); n != 1 {
		t.Errorf("%d administrators created for the new tenant, want 1", n)
	}
}

// A tenant nobody can sign in to must not be left behind.
func TestProvisionTenantIsAtomicWithItsAdministrator(t *testing.T) {
	repo := tenancytest.NewRepository()

	_, err := provisioner(repo, &tenancytest.Admins{}).Execute(ctx, app.ProvisionTenantCommand{
		Slug: "acme", Name: "Acme", Locale: "en", Timezone: "Asia/Riyadh",
		Admin: app.AdminCommand{FullName: "Nobody Reachable"},
	})
	if err == nil {
		t.Fatal("an administrator with no way to sign in was accepted")
	}
	if _, err := repo.FindBySlug(ctx, "acme"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("the tenant outlived the failed administrator: %v", err)
	}
}

func TestAddTenantAdmin(t *testing.T) {
	repo := tenancytest.NewRepository()
	admins := &tenancytest.Admins{}
	add := app.NewAddTenantAdmin(repo, repo, admins)
	change := app.NewChangeTenantStatus(repo, repo, app.NewCachingSlugFinder(repo, 0, time.Now), time.Now)
	tenant := provision(t, repo, "acme")

	account, err := add.Execute(ctx, tenant.ID(), admin)
	if err != nil || account.UserID == uuid.Nil || account.TemporaryPassword == "" {
		t.Fatalf("add administrator: %+v, %v", account, err)
	}
	if n := admins.CreatedFor(tenant.ID()); n != 1 {
		t.Errorf("%d administrators created, want 1", n)
	}

	if _, err := add.Execute(ctx, uuid.New(), admin); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("unknown tenant: got %v, want ErrNotFound", err)
	}

	// A suspended tenant can be given an administrator ahead of its return.
	if _, err := change.Execute(ctx, tenant.ID(), app.ActionSuspend); err != nil {
		t.Fatal(err)
	}
	if _, err := add.Execute(ctx, tenant.ID(), admin); err != nil {
		t.Errorf("suspended tenant: %v", err)
	}
	if _, err := change.Execute(ctx, tenant.ID(), app.ActionArchive); err != nil {
		t.Fatal(err)
	}
	if _, err := add.Execute(ctx, tenant.ID(), admin); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("archived tenant: got %v, want ErrNotFound", err)
	}
}

func TestChangeTenantStatus(t *testing.T) {
	repo := tenancytest.NewRepository()
	cache := app.NewCachingSlugFinder(repo, time.Minute, time.Now)
	change := app.NewChangeTenantStatus(repo, repo, cache, time.Now)
	tenant := provision(t, repo, "acme")

	suspended, err := change.Execute(ctx, tenant.ID(), app.ActionSuspend)
	if err != nil {
		t.Fatalf("suspend: %v", err)
	}
	if suspended.Status() != domain.StatusSuspended {
		t.Errorf("returned status = %q, want suspended", suspended.Status())
	}
	if stored, _ := repo.FindByID(ctx, tenant.ID()); stored.Status() != domain.StatusSuspended {
		t.Errorf("stored status = %q, want suspended", stored.Status())
	}

	if _, err := change.Execute(ctx, tenant.ID(), app.ActionSuspend); !errors.Is(err, domain.ErrInvalidTransition) {
		t.Errorf("suspend twice: got %v, want ErrInvalidTransition", err)
	}
	if _, err := change.Execute(ctx, uuid.New(), app.ActionSuspend); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("unknown tenant: got %v, want ErrNotFound", err)
	}
	if _, err := change.Execute(ctx, tenant.ID(), "explode"); err == nil {
		t.Error("unknown action was accepted")
	}
	if stored, _ := repo.FindByID(ctx, tenant.ID()); stored.Status() != domain.StatusSuspended {
		t.Errorf("status after refused changes = %q, want suspended", stored.Status())
	}
}

func TestResolveTenant(t *testing.T) {
	repo := tenancytest.NewRepository()
	change := app.NewChangeTenantStatus(repo, repo, app.NewCachingSlugFinder(repo, 0, time.Now), time.Now)
	resolve := app.NewResolveTenant(repo)
	tenant := provision(t, repo, "acme")

	for _, identifier := range []string{"acme", "ACME", "  Acme "} {
		got, err := resolve.Execute(ctx, identifier)
		if err != nil || got.ID() != tenant.ID() {
			t.Errorf("resolve %q: got %v, %v", identifier, got, err)
		}
	}
	for _, identifier := range []string{"", "nobody", "not a slug!", "www"} {
		if _, err := resolve.Execute(ctx, identifier); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("resolve %q: got %v, want ErrNotFound", identifier, err)
		}
	}

	if _, err := change.Execute(ctx, tenant.ID(), app.ActionSuspend); err != nil {
		t.Fatal(err)
	}
	if _, err := resolve.Execute(ctx, "acme"); !errors.Is(err, domain.ErrSuspended) {
		t.Errorf("suspended tenant: got %v, want ErrSuspended", err)
	}
	if _, err := change.Execute(ctx, tenant.ID(), app.ActionArchive); err != nil {
		t.Fatal(err)
	}
	if _, err := resolve.Execute(ctx, "acme"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("archived tenant: got %v, want ErrNotFound", err)
	}
}

func TestCachingSlugFinder(t *testing.T) {
	const ttl = 30 * time.Second
	repo := tenancytest.NewRepository()
	clk := newClock()
	cache := app.NewCachingSlugFinder(repo, ttl, clk.Now)
	tenant := provision(t, repo, "acme")
	slug := tenant.Slug()

	find := func() *domain.Tenant {
		t.Helper()
		got, err := cache.FindBySlug(ctx, slug)
		if err != nil {
			t.Fatalf("FindBySlug: %v", err)
		}
		return got
	}
	wantLookups := func(want int) {
		t.Helper()
		if got := repo.SlugLookups(); got != want {
			t.Fatalf("store was queried %d times, want %d", got, want)
		}
	}

	first := find()
	find()
	wantLookups(1) // second call was served from the cache

	// Callers get their own copy: changing one must not poison the cache.
	_ = first.Suspend(clk.Now())
	if find().Status() != domain.StatusActive {
		t.Fatal("mutating a returned tenant changed the cached one")
	}

	clk.Advance(ttl - time.Second)
	find()
	wantLookups(1)

	clk.Advance(time.Second) // exactly at expiry
	find()
	wantLookups(2)

	cache.Invalidate(slug)
	find()
	wantLookups(3)

	// Misses are never cached.
	for range 2 {
		if _, err := cache.FindBySlug(ctx, "ghost"); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("unknown slug: got %v, want ErrNotFound", err)
		}
	}
	wantLookups(5)
}

func TestCachingSlugFinderSeesStatusChangeImmediately(t *testing.T) {
	repo := tenancytest.NewRepository()
	cache := app.NewCachingSlugFinder(repo, time.Hour, time.Now)
	change := app.NewChangeTenantStatus(repo, repo, cache, time.Now)
	resolve := app.NewResolveTenant(cache)
	tenant := provision(t, repo, "acme")

	if _, err := resolve.Execute(ctx, "acme"); err != nil { // warm the cache
		t.Fatal(err)
	}
	if _, err := change.Execute(ctx, tenant.ID(), app.ActionSuspend); err != nil {
		t.Fatal(err)
	}
	if _, err := resolve.Execute(ctx, "acme"); !errors.Is(err, domain.ErrSuspended) {
		t.Errorf("after suspend: got %v, want ErrSuspended despite the warm cache", err)
	}
}

func TestCachingSlugFinderDisabled(t *testing.T) {
	repo := tenancytest.NewRepository()
	cache := app.NewCachingSlugFinder(repo, 0, time.Now)
	tenant := provision(t, repo, "acme")

	for range 3 {
		if _, err := cache.FindBySlug(ctx, tenant.Slug()); err != nil {
			t.Fatal(err)
		}
	}
	if got := repo.SlugLookups(); got != 3 {
		t.Errorf("with caching disabled the store was queried %d times, want 3", got)
	}
}

func TestListTenantsPagination(t *testing.T) {
	repo := tenancytest.NewRepository()
	queries := app.NewTenantQueries(repo)
	var want []uuid.UUID
	for i := range 5 {
		want = append(want, provision(t, repo, fmt.Sprintf("tenant-%d", i)).ID())
	}

	var got []uuid.UUID
	var cursor uuid.UUID
	pages := 0
	for {
		page, err := queries.List(ctx, app.ListTenantsQuery{After: cursor, Limit: 2})
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		pages++
		if len(page.Items) > 2 {
			t.Fatalf("page has %d items, limit was 2", len(page.Items))
		}
		for _, tenant := range page.Items {
			got = append(got, tenant.ID())
		}
		if page.Next == uuid.Nil {
			break
		}
		cursor = page.Next
	}

	if pages != 3 {
		t.Errorf("walked %d pages, want 3 (2+2+1)", pages)
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("paged through %v\nwant creation order %v", got, want)
	}

	// An exactly full last page must not advertise another page.
	page, err := queries.List(ctx, app.ListTenantsQuery{Limit: 5})
	if err != nil || len(page.Items) != 5 || page.Next != uuid.Nil {
		t.Errorf("full last page: %d items, next=%v, err=%v; want 5 items and no cursor", len(page.Items), page.Next, err)
	}
	// Zero means the default size; oversized limits are clamped, not rejected.
	if page, err := queries.List(ctx, app.ListTenantsQuery{}); err != nil || len(page.Items) != 5 {
		t.Errorf("default limit: %d items, err=%v", len(page.Items), err)
	}
	if page, err := queries.List(ctx, app.ListTenantsQuery{Limit: 1_000_000}); err != nil || len(page.Items) != 5 {
		t.Errorf("oversized limit: %d items, err=%v", len(page.Items), err)
	}
}
