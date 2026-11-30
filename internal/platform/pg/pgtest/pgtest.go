// Package pgtest connects integration tests to a real PostgreSQL database.
//
// Tests that use it are skipped unless both TEST_DATABASE_URL (the restricted
// API role) and TEST_MIGRATE_DATABASE_URL (the schema owner) are set, so
// `go test ./...` stays hermetic by default. See `make test-integration`.
package pgtest

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
	"github.com/omeryilmazbusiness/hajj-cc-be/migrations"
)

const (
	appURLEnv   = "TEST_DATABASE_URL"
	ownerURLEnv = "TEST_MIGRATE_DATABASE_URL"
)

var (
	migrateOnce sync.Once
	migrateErr  error
)

// App returns a pool connected as the restricted API role to a fully migrated
// schema. Tests share the database, so they must create uniquely named data
// rather than assume empty tables.
func App(t *testing.T) *pgxpool.Pool {
	t.Helper()
	return AppWithMaxConns(t, 4)
}

// AppWithMaxConns is App with a chosen pool size. A pool of one makes every
// statement reuse the same connection, which is what leak tests need.
func AppWithMaxConns(t *testing.T, maxConns int32) *pgxpool.Pool {
	t.Helper()
	appURL, _ := urls(t)
	migrate(t)

	pool, err := pg.Connect(context.Background(), appURL, maxConns)
	if err != nil {
		t.Fatalf("connect as API role: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// Owner returns a dedicated connection as the schema owner, for test setup
// that the API role is deliberately not allowed to do.
func Owner(t *testing.T) *pgx.Conn {
	t.Helper()
	_, ownerURL := urls(t)

	conn, err := pgx.Connect(context.Background(), ownerURL)
	if err != nil {
		t.Fatalf("connect as schema owner: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	return conn
}

// NewTenant stores an active tenant nothing else uses and returns its id. The
// tenant, and every row stored under it, is removed when the test ends.
func NewTenant(t *testing.T) uuid.UUID {
	t.Helper()
	id := uuid.Must(uuid.NewV7())
	owner := Owner(t)
	t.Cleanup(func() {
		if err := removeTenant(context.Background(), owner, id); err != nil {
			t.Errorf("remove test tenant %s: %v", id, err)
		}
	})
	// The id's random tail keeps slugs of concurrent test runs apart.
	slug := "it-" + strings.ReplaceAll(id.String(), "-", "")[12:]
	_, err := owner.Exec(context.Background(), `
		INSERT INTO tenants (id, slug, name, status, default_locale, timezone, created_at, updated_at)
		VALUES ($1, $2, 'Integration Test Tenant', 'active', 'ar', 'Asia/Riyadh', now(), now())`, id, slug)
	if err != nil {
		t.Fatalf("insert test tenant: %v", err)
	}
	return id
}

// RemoveTenantAfter registers a cleanup that deletes the tenant and every row
// stored under it. The API role can do neither, by design; the schema owner
// can, and tests must, because the test database may be a developer's own.
func RemoveTenantAfter(t *testing.T, tenantID uuid.UUID) {
	t.Helper()
	owner := Owner(t)
	t.Cleanup(func() {
		if err := removeTenant(context.Background(), owner, tenantID); err != nil {
			t.Errorf("remove test tenant %s: %v", tenantID, err)
		}
	})
}

func removeTenant(ctx context.Context, owner *pgx.Conn, tenantID uuid.UUID) error {
	rows, err := owner.Query(ctx, `
		SELECT c.relname
		FROM pg_attribute a
		JOIN pg_class c ON c.oid = a.attrelid
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE a.attname = 'tenant_id' AND NOT a.attisdropped AND c.relkind = 'r' AND n.nspname = current_schema()`)
	if err != nil {
		return err
	}
	pending, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}

	return pgx.BeginFunc(ctx, owner, func(tx pgx.Tx) error {
		// Row-level security is forced on the owner as well.
		if _, err := tx.Exec(ctx, "SELECT set_config('app.tenant_id', $1, true)", tenantID.String()); err != nil {
			return err
		}
		// The tables reference each other. Rather than keep a deletion order
		// in step with the schema, delete what can be deleted and come back
		// for the rest: every pass frees at least one more table.
		for len(pending) > 0 {
			var blocked []string
			var lastErr error
			for _, table := range pending {
				err := pgx.BeginFunc(ctx, tx, func(sp pgx.Tx) error {
					_, err := sp.Exec(ctx, "DELETE FROM "+pgx.Identifier{table}.Sanitize()+" WHERE tenant_id = $1", tenantID)
					return err
				})
				// Other packages' tests create and drop tables of their
				// own while this runs; one that is gone has nothing left
				// to delete.
				if err != nil && !isUndefinedTable(err) {
					blocked, lastErr = append(blocked, table), err
				}
			}
			if len(blocked) == len(pending) {
				return lastErr
			}
			pending = blocked
		}
		_, err := tx.Exec(ctx, "DELETE FROM tenants WHERE id = $1", tenantID)
		return err
	})
}

func urls(t *testing.T) (appURL, ownerURL string) {
	t.Helper()
	appURL, ownerURL = os.Getenv(appURLEnv), os.Getenv(ownerURLEnv)
	if appURL == "" || ownerURL == "" {
		t.Skipf("PostgreSQL integration test: set %s and %s to run", appURLEnv, ownerURLEnv)
	}
	return appURL, ownerURL
}

func migrate(t *testing.T) {
	t.Helper()
	_, ownerURL := urls(t)
	migrateOnce.Do(func() {
		ctx := context.Background()
		conn, err := pgx.Connect(ctx, ownerURL)
		if err != nil {
			migrateErr = err
			return
		}
		defer conn.Close(ctx)
		_, migrateErr = pg.Migrate(ctx, conn, migrations.FS, slog.New(slog.NewTextHandler(io.Discard, nil)))
	})
	if migrateErr != nil {
		t.Fatalf("migrate test database: %v", migrateErr)
	}
}

func isUndefinedTable(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "42P01"
}
