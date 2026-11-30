// Command migrate applies pending schema migrations and exits.
//
// It is a separate binary from the API on purpose: migrations need the schema
// owner's credentials, and the API must never hold them.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/jackc/pgx/v5"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
	"github.com/omeryilmazbusiness/hajj-cc-be/migrations"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "migrate:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	dsn := os.Getenv("MIGRATE_DATABASE_URL")
	if dsn == "" {
		return errors.New("MIGRATE_DATABASE_URL is required (the schema owner, not the API role)")
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer conn.Close(context.WithoutCancel(ctx))

	applied, err := pg.Migrate(ctx, conn, migrations.FS, log)
	if err != nil {
		return err
	}
	log.Info("schema is up to date", slog.Int("applied", applied))
	return nil
}
