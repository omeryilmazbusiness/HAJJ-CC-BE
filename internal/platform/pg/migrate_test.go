package pg_test

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg/pgtest"
)

// isolatedSchema points conn at a fresh schema so that migrator tests have
// their own schema_migrations table and cannot disturb the real one.
func isolatedSchema(t *testing.T, conn *pgx.Conn) {
	t.Helper()
	ctx := context.Background()
	schema := "migtest_" + randomHex(t)
	if _, err := conn.Exec(ctx, "CREATE SCHEMA "+schema+"; SET search_path TO "+schema); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	t.Cleanup(func() { _, _ = conn.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") })
}

func sqlFiles(files map[string]string) fstest.MapFS {
	fsys := fstest.MapFS{}
	for name, body := range files {
		fsys[name] = &fstest.MapFile{Data: []byte(body)}
	}
	return fsys
}

func TestMigrate(t *testing.T) {
	ctx := context.Background()
	conn := pgtest.Owner(t)
	isolatedSchema(t, conn)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	tableExists := func(name string) bool {
		t.Helper()
		var exists bool
		if err := conn.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", name).Scan(&exists); err != nil {
			t.Fatalf("look up table %s: %v", name, err)
		}
		return exists
	}
	mustApply := func(files map[string]string, want int) {
		t.Helper()
		got, err := pg.Migrate(ctx, conn, sqlFiles(files), log)
		if err != nil {
			t.Fatalf("Migrate: %v", err)
		}
		if got != want {
			t.Fatalf("Migrate applied %d migrations, want %d", got, want)
		}
	}
	mustFail := func(files map[string]string, wantInError string) {
		t.Helper()
		_, err := pg.Migrate(ctx, conn, sqlFiles(files), log)
		if err == nil || !strings.Contains(err.Error(), wantInError) {
			t.Fatalf("Migrate: got %v, want an error containing %q", err, wantInError)
		}
	}

	v1 := map[string]string{
		"0001_first.sql":  "CREATE TABLE one (id int); CREATE TABLE one_b (id int);",
		"0002_second.sql": "CREATE TABLE two (id int);",
	}
	mustApply(v1, 2)
	if !tableExists("one") || !tableExists("one_b") || !tableExists("two") {
		t.Fatal("multi-statement migrations were not fully applied")
	}

	mustApply(v1, 0) // idempotent

	v2 := map[string]string{
		"0001_first.sql":  v1["0001_first.sql"],
		"0002_second.sql": v1["0002_second.sql"],
		"0003_third.sql":  "CREATE TABLE three (id int);",
	}
	mustApply(v2, 1) // only the new one

	t.Run("an applied migration must not be edited", func(t *testing.T) {
		edited := map[string]string{
			"0001_first.sql":  "CREATE TABLE one (id bigint);",
			"0002_second.sql": v2["0002_second.sql"],
			"0003_third.sql":  v2["0003_third.sql"],
		}
		mustFail(edited, "was modified after it was applied")
	})

	t.Run("a binary older than the schema refuses to run", func(t *testing.T) {
		mustFail(v1, "older than the schema")
	})

	t.Run("a failing migration leaves nothing behind", func(t *testing.T) {
		broken := map[string]string{
			"0001_first.sql":  v2["0001_first.sql"],
			"0002_second.sql": v2["0002_second.sql"],
			"0003_third.sql":  v2["0003_third.sql"],
			"0004_broken.sql": "CREATE TABLE four (id int); SELECT 1/0;",
		}
		mustFail(broken, "0004_broken")
		if tableExists("four") {
			t.Error("table from the failed migration still exists")
		}
		mustApply(v2, 0) // and it was not recorded as applied
	})

	t.Run("file names are validated", func(t *testing.T) {
		mustFail(map[string]string{"first.sql": "SELECT 1;"}, "must be named")
		mustFail(map[string]string{"0001_a.sql": "SELECT 1;", "0001_b.sql": "SELECT 1;"}, "share number")
	})
}
