package pg_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg/pgtest"
)

func TestTenantQuerierRequiresTenantScope(t *testing.T) {
	db := pg.NewDB(nil)

	if _, err := db.TenantQuerier(context.Background()); !errors.Is(err, pg.ErrNoTenantScope) {
		t.Fatalf("TenantQuerier outside a transaction: got %v, want ErrNoTenantScope", err)
	}
	err := db.WithinTenantTx(context.Background(), uuid.Nil, func(context.Context) error { return nil })
	if !errors.Is(err, pg.ErrNoTenantScope) {
		t.Fatalf("WithinTenantTx(uuid.Nil): got %v, want ErrNoTenantScope", err)
	}
}

// probeTable creates a throwaway tenant-owned table the way a module's
// migration would, and returns its name.
func probeTable(t *testing.T, owner *pgx.Conn) string {
	t.Helper()
	ctx := context.Background()
	table := "rls_probe_" + randomHex(t)

	_, err := owner.Exec(ctx, `
		CREATE TABLE `+table+` (id uuid PRIMARY KEY, tenant_id uuid NOT NULL, note text NOT NULL);
		SELECT app_enable_tenant_rls('`+table+`');
		GRANT SELECT, INSERT, UPDATE, DELETE ON `+table+` TO hajjcc_app;`)
	if err != nil {
		t.Fatalf("create probe table: %v", err)
	}
	t.Cleanup(func() { _, _ = owner.Exec(context.Background(), "DROP TABLE "+table) })
	return table
}

func TestTenantIsolation(t *testing.T) {
	ctx := context.Background()
	owner := pgtest.Owner(t)
	// One connection: every statement below reuses it, so a tenant binding
	// that outlived its transaction would be caught.
	pool := pgtest.AppWithMaxConns(t, 1)
	db := pg.NewDB(pool)
	table := probeTable(t, owner)

	tenantA, tenantB := uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())
	insert := func(tenantScope, rowTenant uuid.UUID, note string) error {
		return db.WithinTenantTx(ctx, tenantScope, func(ctx context.Context) error {
			q, err := db.TenantQuerier(ctx)
			if err != nil {
				return err
			}
			_, err = q.Exec(ctx, "INSERT INTO "+table+" (id, tenant_id, note) VALUES ($1, $2, $3)",
				uuid.Must(uuid.NewV7()), rowTenant, note)
			return err
		})
	}
	notes := func(q pg.Querier) []string {
		t.Helper()
		rows, err := q.Query(ctx, "SELECT note FROM "+table+" ORDER BY note")
		if err != nil {
			t.Fatalf("select notes: %v", err)
		}
		got, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatalf("select notes: %v", err)
		}
		return got
	}
	notesAs := func(tenant uuid.UUID) (got []string) {
		t.Helper()
		err := db.WithinTenantTx(ctx, tenant, func(ctx context.Context) error {
			got = notes(db.Querier(ctx))
			return nil
		})
		if err != nil {
			t.Fatalf("read as tenant: %v", err)
		}
		return got
	}

	if err := insert(tenantA, tenantA, "a1"); err != nil {
		t.Fatalf("insert for tenant A: %v", err)
	}
	if err := insert(tenantA, tenantA, "a2"); err != nil {
		t.Fatalf("insert for tenant A: %v", err)
	}
	if err := insert(tenantB, tenantB, "b1"); err != nil {
		t.Fatalf("insert for tenant B: %v", err)
	}

	t.Run("a tenant sees only its own rows", func(t *testing.T) {
		if got := notesAs(tenantA); len(got) != 2 || got[0] != "a1" || got[1] != "a2" {
			t.Errorf("tenant A sees %v, want [a1 a2]", got)
		}
		if got := notesAs(tenantB); len(got) != 1 || got[0] != "b1" {
			t.Errorf("tenant B sees %v, want [b1]", got)
		}
	})

	t.Run("writing a row for another tenant is rejected", func(t *testing.T) {
		err := insert(tenantA, tenantB, "smuggled")
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
			t.Fatalf("cross-tenant insert: got %v, want insufficient_privilege (42501)", err)
		}
		if got := notesAs(tenantB); len(got) != 1 {
			t.Errorf("tenant B rows after rejected insert: %v, want only [b1]", got)
		}
	})

	t.Run("updates and deletes cannot reach another tenant", func(t *testing.T) {
		err := db.WithinTenantTx(ctx, tenantA, func(ctx context.Context) error {
			q := db.Querier(ctx)
			updated, err := q.Exec(ctx, "UPDATE "+table+" SET note = 'hijacked' WHERE tenant_id = $1", tenantB)
			if err != nil {
				return err
			}
			deleted, err := q.Exec(ctx, "DELETE FROM "+table+" WHERE tenant_id = $1", tenantB)
			if err != nil {
				return err
			}
			if updated.RowsAffected() != 0 || deleted.RowsAffected() != 0 {
				t.Errorf("tenant A changed %d and deleted %d rows of tenant B", updated.RowsAffected(), deleted.RowsAffected())
			}
			return nil
		})
		if err != nil {
			t.Fatalf("cross-tenant update/delete: %v", err)
		}
		if got := notesAs(tenantB); len(got) != 1 || got[0] != "b1" {
			t.Errorf("tenant B sees %v, want [b1]", got)
		}
	})

	t.Run("without a tenant nothing is visible, even on a reused connection", func(t *testing.T) {
		if got := notes(pool); len(got) != 0 {
			t.Errorf("unscoped query sees %v, want nothing", got)
		}
		err := db.WithinTx(ctx, func(ctx context.Context) error {
			if got := notes(db.Querier(ctx)); len(got) != 0 {
				t.Errorf("control-plane transaction sees %v, want nothing", got)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("control-plane transaction: %v", err)
		}
	})

	t.Run("a transaction cannot switch tenant", func(t *testing.T) {
		err := db.WithinTenantTx(ctx, tenantA, func(ctx context.Context) error {
			return db.WithinTenantTx(ctx, tenantB, func(context.Context) error { return nil })
		})
		if !errors.Is(err, pg.ErrTenantScopeMismatch) {
			t.Fatalf("nested tenant switch: got %v, want ErrTenantScopeMismatch", err)
		}
		err = db.WithinTx(ctx, func(ctx context.Context) error {
			return db.WithinTenantTx(ctx, tenantA, func(context.Context) error { return nil })
		})
		if !errors.Is(err, pg.ErrTenantScopeMismatch) {
			t.Fatalf("tenant scope inside control-plane transaction: got %v, want ErrTenantScopeMismatch", err)
		}
	})

	t.Run("an error rolls the transaction back", func(t *testing.T) {
		boom := errors.New("boom")
		err := db.WithinTenantTx(ctx, tenantA, func(ctx context.Context) error {
			if _, err := db.Querier(ctx).Exec(ctx, "INSERT INTO "+table+" (id, tenant_id, note) VALUES ($1, $2, 'a3')",
				uuid.Must(uuid.NewV7()), tenantA); err != nil {
				return err
			}
			return boom
		})
		if !errors.Is(err, boom) {
			t.Fatalf("got %v, want boom", err)
		}
		if got := notesAs(tenantA); len(got) != 2 {
			t.Errorf("tenant A sees %v after rollback, want [a1 a2]", got)
		}
	})
}

func TestAssertRLSEnforced(t *testing.T) {
	ctx := context.Background()

	if err := pg.AssertRLSEnforced(ctx, pgtest.App(t)); err != nil {
		t.Errorf("restricted API role was rejected: %v", err)
	}

	owner := pgtest.Owner(t)
	var exempt bool
	if err := owner.QueryRow(ctx, "SELECT rolsuper OR rolbypassrls FROM pg_roles WHERE rolname = current_user").Scan(&exempt); err != nil {
		t.Fatalf("inspect owner role: %v", err)
	}
	if !exempt {
		t.Skip("schema owner is not exempt from RLS in this environment")
	}
	if err := pg.AssertRLSEnforced(ctx, owner); err == nil {
		t.Error("a role that bypasses RLS was accepted")
	}
}

func TestConnectAssumesAppRoleWhenDSNBypassesRLS(t *testing.T) {
	ctx := context.Background()
	ownerURL := os.Getenv("TEST_MIGRATE_DATABASE_URL")
	if ownerURL == "" {
		t.Skip("TEST_MIGRATE_DATABASE_URL not set")
	}

	owner := pgtest.Owner(t)
	var exempt bool
	if err := owner.QueryRow(ctx, "SELECT rolsuper OR rolbypassrls FROM pg_roles WHERE rolname = current_user").Scan(&exempt); err != nil {
		t.Fatalf("inspect owner role: %v", err)
	}
	if !exempt {
		t.Skip("schema owner is not exempt from RLS in this environment")
	}

	pool, err := pg.Connect(ctx, ownerURL, 2)
	if err != nil {
		t.Fatalf("Connect with bypassing DSN: %v", err)
	}
	defer pool.Close()

	if err := pg.AssertRLSEnforced(ctx, pool); err != nil {
		t.Fatalf("pool after Connect should enforce RLS: %v", err)
	}
	var current string
	if err := pool.QueryRow(ctx, "SELECT current_user").Scan(&current); err != nil {
		t.Fatalf("current_user: %v", err)
	}
	if current != "hajjcc_app" {
		t.Fatalf("current_user = %q, want hajjcc_app", current)
	}
}

func randomHex(t *testing.T) string {
	t.Helper()
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}
