package postgres_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/company/adapter/postgres"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/company/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg/pgtest"
)

func TestProfile(t *testing.T) {
	db, ctx := pg.NewDB(pgtest.App(t)), context.Background()
	repo, first, second := postgres.NewRepository(db), pgtest.NewTenant(t), pgtest.NewTenant(t)
	find := func(tenant uuid.UUID) (p *domain.Profile) {
		t.Helper()
		if err := db.WithinTenantTx(ctx, tenant, func(ctx context.Context) (err error) { p, err = repo.Find(ctx, tenant); return err }); err != nil {
			t.Fatal(err)
		}
		return p
	}
	untouched := find(second)
	if p := find(first); p.Name == "" || !p.UpdatedAt.IsZero() || p.Limits != domain.Unsaved("").Limits || p.WarnPercent != 75 {
		t.Fatalf("before anything is saved: %+v", p)
	}
	now, user := time.Now().UTC().Truncate(time.Microsecond), uuid.New()
	next := domain.Profile{Name: "Emaar Hajj", NameAr: "إعمار", RegistrationNo: "4030041227", VATNo: "300004121700003", City: "Makkah", PhoneCountry: "SA", Phone: "12 555 0100",
		Logo: "data:image/png;base64,AAAA", Limits: domain.Limits{Critical: 6, High: 24, Medium: 48, Low: 72}, WarnPercent: 50, UpdatedBy: user, UpdatedAt: now}
	for range 2 { // the first time it is made, then it is changed
		if err := db.WithinTenantTx(ctx, first, func(ctx context.Context) error {
			q, err := db.TenantQuerier(ctx)
			if err != nil {
				return err
			}
			if _, err := q.Exec(ctx, `INSERT INTO users (id, tenant_id, email, full_name, status, password_hash, must_change_password, created_at, updated_at)
				VALUES ($1, $2, 'gpm@example.test', 'The GPM', 'active', 'hash', false, now(), now()) ON CONFLICT DO NOTHING`, user, first); err != nil {
				return err
			}
			return repo.Save(ctx, first, &next)
		}); err != nil {
			t.Fatal(err)
		}
		got := find(first)
		got.UpdatedBy = user
		if *got != next {
			t.Fatalf("got %+v\nwant %+v", got, next)
		}
		next.City, next.Name = "Jeddah", "Emaar"
	}
	if p := find(second); *p != *untouched {
		t.Fatalf("another company changed: %+v", p)
	}
}
