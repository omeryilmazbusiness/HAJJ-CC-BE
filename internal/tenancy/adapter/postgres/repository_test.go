package postgres_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg/pgtest"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/tenancy/adapter/postgres"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/tenancy/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/tenancy/domain"
)

var ctx = context.Background()

func setup(t *testing.T) (*pg.DB, *postgres.Repository) {
	t.Helper()
	db := pg.NewDB(pgtest.App(t))
	return db, postgres.NewRepository(db)
}

// newTenant builds a tenant with a slug nothing else uses, because the test
// database may be the developer's own. Whatever the test stores under its id
// is removed afterwards by the schema owner; the API role cannot delete
// tenants.
func newTenant(t *testing.T) *domain.Tenant {
	t.Helper()
	suffix := make([]byte, 6)
	if _, err := rand.Read(suffix); err != nil {
		t.Fatal(err)
	}
	id := uuid.Must(uuid.NewV7())
	owner := pgtest.Owner(t)
	t.Cleanup(func() {
		if _, err := owner.Exec(ctx, "DELETE FROM tenants WHERE id = $1", id); err != nil {
			t.Errorf("remove test tenant: %v", err)
		}
	})
	tenant, err := domain.NewTenant(domain.NewTenantParams{
		ID:       id,
		Slug:     "it-" + hex.EncodeToString(suffix),
		Name:     "Integration Tenant",
		Locale:   "ar",
		Timezone: "Asia/Riyadh",
		Now:      time.Now(),
	})
	if err != nil {
		t.Fatalf("new tenant: %v", err)
	}
	return tenant
}

func insert(t *testing.T, repo *postgres.Repository) *domain.Tenant {
	t.Helper()
	tenant := newTenant(t)
	if err := repo.Insert(ctx, tenant); err != nil {
		t.Fatalf("insert: %v", err)
	}
	return tenant
}

func TestInsertAndFind(t *testing.T) {
	_, repo := setup(t)
	tenant := insert(t, repo)

	byID, err := repo.FindByID(ctx, tenant.ID())
	if err != nil {
		t.Fatalf("FindByID: %v", err)
	}
	// Equality after a round trip is what the domain's timestamp
	// normalisation exists for.
	if byID.Snapshot() != tenant.Snapshot() {
		t.Errorf("FindByID returned %+v\nwant %+v", byID.Snapshot(), tenant.Snapshot())
	}

	bySlug, err := repo.FindBySlug(ctx, tenant.Slug())
	if err != nil {
		t.Fatalf("FindBySlug: %v", err)
	}
	if bySlug.Snapshot() != tenant.Snapshot() {
		t.Errorf("FindBySlug returned %+v\nwant %+v", bySlug.Snapshot(), tenant.Snapshot())
	}
}

func TestNotFound(t *testing.T) {
	_, repo := setup(t)

	if _, err := repo.FindByID(ctx, uuid.New()); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("FindByID: got %v, want ErrNotFound", err)
	}
	if _, err := repo.FindBySlug(ctx, "no-such-tenant-anywhere"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("FindBySlug: got %v, want ErrNotFound", err)
	}
	if err := repo.Update(ctx, newTenant(t)); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Update of an unsaved tenant: got %v, want ErrNotFound", err)
	}
}

func TestSlugIsUnique(t *testing.T) {
	_, repo := setup(t)
	first := insert(t, repo)

	s := newTenant(t).Snapshot()
	s.Slug = first.Slug()
	if err := repo.Insert(ctx, domain.Rehydrate(s)); !errors.Is(err, domain.ErrSlugTaken) {
		t.Fatalf("duplicate slug: got %v, want ErrSlugTaken", err)
	}

	// Archiving does not free the slug.
	if err := first.Archive(time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := repo.Update(ctx, first); err != nil {
		t.Fatalf("update: %v", err)
	}
	if err := repo.Insert(ctx, domain.Rehydrate(s)); !errors.Is(err, domain.ErrSlugTaken) {
		t.Errorf("slug of an archived tenant: got %v, want ErrSlugTaken", err)
	}
}

func TestDatabaseRejectsWhatTheDomainRejects(t *testing.T) {
	_, repo := setup(t)

	// Rehydrate skips validation, standing in for a bug or a manual edit.
	badStatus := newTenant(t).Snapshot()
	badStatus.Status = "deleted"
	if err := repo.Insert(ctx, domain.Rehydrate(badStatus)); err == nil {
		t.Error("a tenant with an unknown status was stored")
	}
	badSlug := newTenant(t).Snapshot()
	badSlug.Slug = "Not A Slug"
	if err := repo.Insert(ctx, domain.Rehydrate(badSlug)); err == nil {
		t.Error("a tenant with a malformed slug was stored")
	}
}

func TestList(t *testing.T) {
	_, repo := setup(t)
	a, b, c := insert(t, repo), insert(t, repo), insert(t, repo)

	// Other rows exist in the shared database, but these three were created
	// last and UUIDv7 ids are time-ordered, so they come right after a.
	got, err := repo.List(ctx, a.ID(), 10)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != 2 || got[0].ID() != b.ID() || got[1].ID() != c.ID() {
		t.Errorf("List after a returned %d tenants, want exactly [b c] in order", len(got))
	}

	limited, err := repo.List(ctx, a.ID(), 1)
	if err != nil || len(limited) != 1 || limited[0].ID() != b.ID() {
		t.Errorf("List with limit 1: got %d tenants, err %v; want [b]", len(limited), err)
	}

	fromStart, err := repo.List(ctx, uuid.Nil, 1)
	if err != nil || len(fromStart) != 1 {
		t.Errorf("List from the start: got %d tenants, err %v; want 1", len(fromStart), err)
	}
}

// Two operators changing the same tenant at once must be serialised by the
// row lock: exactly one suspend succeeds, the other sees the new state.
func TestConcurrentStatusChangesAreSerialised(t *testing.T) {
	db, repo := setup(t)
	tenant := insert(t, repo)
	change := app.NewChangeTenantStatus(db, repo, app.NewCachingSlugFinder(repo, 0, time.Now), time.Now)

	const operators = 8
	errs := make([]error, operators)
	var wg sync.WaitGroup
	for i := range operators {
		wg.Go(func() { _, errs[i] = change.Execute(ctx, tenant.ID(), app.ActionSuspend) })
	}
	wg.Wait()

	succeeded := 0
	for _, err := range errs {
		switch {
		case err == nil:
			succeeded++
		case !errors.Is(err, domain.ErrInvalidTransition):
			t.Errorf("unexpected error: %v", err)
		}
	}
	if succeeded != 1 {
		t.Errorf("%d of %d concurrent suspends succeeded, want exactly 1", succeeded, operators)
	}
	stored, err := repo.FindByID(ctx, tenant.ID())
	if err != nil || stored.Status() != domain.StatusSuspended {
		t.Errorf("stored status %v (err %v), want suspended", stored.Status(), err)
	}
}

func TestStatusChangeRollsBackOnFailure(t *testing.T) {
	db, repo := setup(t)
	tenant := insert(t, repo)

	boom := errors.New("boom")
	err := db.WithinTx(ctx, func(ctx context.Context) error {
		locked, err := repo.LockByID(ctx, tenant.ID())
		if err != nil {
			return err
		}
		if err := locked.Suspend(time.Now()); err != nil {
			return err
		}
		if err := repo.Update(ctx, locked); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("got %v, want boom", err)
	}
	stored, err := repo.FindByID(ctx, tenant.ID())
	if err != nil || stored.Status() != domain.StatusActive {
		t.Errorf("status after rollback: %v (err %v), want active", stored.Status(), err)
	}
}

func TestAPIRoleCannotDeleteTenants(t *testing.T) {
	db, repo := setup(t)
	tenant := insert(t, repo)

	if _, err := db.Querier(ctx).Exec(ctx, "DELETE FROM tenants WHERE id = $1", tenant.ID()); err == nil {
		t.Error("the API role was allowed to delete a tenant")
	}
	if _, err := repo.FindByID(ctx, tenant.ID()); err != nil {
		t.Errorf("tenant is gone: %v", err)
	}
}
