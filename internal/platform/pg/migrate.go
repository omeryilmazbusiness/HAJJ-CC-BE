package pg

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// migrationLockID serialises concurrent migrators (several deploy jobs, or
// test packages running in parallel). The value is arbitrary but fixed.
const migrationLockID int64 = 0x68616a6a6363 // "hajjcc"

var migrationName = regexp.MustCompile(`^(\d{4})_[a-z0-9_]+\.sql$`)

type migration struct {
	version  string // file name without extension, e.g. "0002_tenancy"
	sql      string
	checksum string
}

// Migrate applies every pending *.sql file in fsys, in file-name order, each in
// its own transaction. Migrations are forward-only and immutable: editing an
// applied file is an error, as is running a binary older than the database.
//
// conn must belong to the schema owner, never to the restricted API role.
func Migrate(ctx context.Context, conn *pgx.Conn, fsys fs.FS, log *slog.Logger) (applied int, err error) {
	migrations, err := loadMigrations(fsys)
	if err != nil {
		return 0, err
	}

	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", migrationLockID); err != nil {
		return 0, fmt.Errorf("acquire migration lock: %w", err)
	}
	defer func() {
		// Release even if ctx was cancelled; the lock is session-scoped.
		unlockCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_, _ = conn.Exec(unlockCtx, "SELECT pg_advisory_unlock($1)", migrationLockID)
	}()

	if _, err := conn.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version    text PRIMARY KEY,
			checksum   text NOT NULL,
			applied_at timestamptz NOT NULL DEFAULT now()
		)`); err != nil {
		return 0, fmt.Errorf("create schema_migrations: %w", err)
	}

	done, err := appliedMigrations(ctx, conn)
	if err != nil {
		return 0, err
	}
	known := make(map[string]bool, len(migrations))
	for _, m := range migrations {
		known[m.version] = true
	}
	for version := range done {
		if !known[version] {
			return 0, fmt.Errorf("database has migration %s unknown to this build: the binary is older than the schema", version)
		}
	}

	for _, m := range migrations {
		if sum, ok := done[m.version]; ok {
			if sum != m.checksum {
				return applied, fmt.Errorf("migration %s was modified after it was applied: add a new migration instead", m.version)
			}
			continue
		}
		err := pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
			// No arguments: pgx uses the simple protocol, which accepts a
			// multi-statement script.
			if _, err := tx.Exec(ctx, m.sql); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, "INSERT INTO schema_migrations (version, checksum) VALUES ($1, $2)", m.version, m.checksum)
			return err
		})
		if err != nil {
			return applied, fmt.Errorf("apply migration %s: %w", m.version, err)
		}
		applied++
		log.InfoContext(ctx, "migration applied", slog.String("version", m.version))
	}
	return applied, nil
}

func loadMigrations(fsys fs.FS) ([]migration, error) {
	names, err := fs.Glob(fsys, "*.sql")
	if err != nil {
		return nil, fmt.Errorf("list migrations: %w", err)
	}
	slices.Sort(names)

	numbers := map[string]string{}
	migrations := make([]migration, 0, len(names))
	for _, name := range names {
		match := migrationName.FindStringSubmatch(name)
		if match == nil {
			return nil, fmt.Errorf("migration %q must be named NNNN_description.sql", name)
		}
		if other, dup := numbers[match[1]]; dup {
			return nil, fmt.Errorf("migrations %q and %q share number %s", other, name, match[1])
		}
		numbers[match[1]] = name

		body, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, fmt.Errorf("read migration %s: %w", name, err)
		}
		sum := sha256.Sum256(body)
		migrations = append(migrations, migration{
			version:  strings.TrimSuffix(name, ".sql"),
			sql:      string(body),
			checksum: hex.EncodeToString(sum[:]),
		})
	}
	return migrations, nil
}

func appliedMigrations(ctx context.Context, conn *pgx.Conn) (map[string]string, error) {
	rows, err := conn.Query(ctx, "SELECT version, checksum FROM schema_migrations")
	if err != nil {
		return nil, fmt.Errorf("read schema_migrations: %w", err)
	}
	defer rows.Close()

	done := map[string]string{}
	for rows.Next() {
		var version, checksum string
		if err := rows.Scan(&version, &checksum); err != nil {
			return nil, fmt.Errorf("read schema_migrations: %w", err)
		}
		done[version] = checksum
	}
	return done, rows.Err()
}
