// Package pgtest connects integration tests to a real PostgreSQL database.
//
// Tests that use it are skipped unless both TEST_DATABASE_URL (the restricted
// API role) and TEST_MIGRATE_DATABASE_URL (the schema owner) are set, so
// `go test ./...` stays hermetic by default. See `make test-integration`.
package pgtest

import (
	"context"
	"io"
	"log/slog"
	"os"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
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
