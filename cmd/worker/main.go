// Command worker drains the transactional outbox and runs SLA escalation.
//
// It needs DATABASE_URL (restricted API role). For each active tenant it
// opens a tenant-scoped transaction, processes due SLA flags, then marks
// pending outbox events processed after logging them. Real notification
// channels replace the log sink later.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	auditpg "github.com/omeryilmazbusiness/hajj-cc-be/internal/audit/adapter/postgres"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
	workpg "github.com/omeryilmazbusiness/hajj-cc-be/internal/work/adapter/postgres"
	workapp "github.com/omeryilmazbusiness/hajj-cc-be/internal/work/app"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(ctx, log); err != nil {
		fmt.Fprintln(os.Stderr, "worker:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, log *slog.Logger) error {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		return fmt.Errorf("DATABASE_URL is required")
	}
	pool, err := pg.Connect(ctx, dsn, 4)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := pg.AssertRLSEnforced(ctx, pool); err != nil {
		return err
	}

	db := pg.NewDB(pool)
	auditLog := auditpg.NewRecorder(db)
	tasks := workpg.NewTaskRepository(db)
	outbox := workpg.NewOutboxRepository(db)
	escalator := workapp.NewEscalator(db, tasks, outbox, auditLog, time.Now)

	interval := 15 * time.Second
	if raw := os.Getenv("WORKER_INTERVAL"); raw != "" {
		if d, err := time.ParseDuration(raw); err == nil && d >= time.Second {
			interval = d
		}
	}
	log.Info("worker started", slog.Duration("interval", interval))

	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if err := tick(ctx, db, pool, escalator, outbox, log); err != nil {
			log.Error("worker tick failed", slog.String("error", err.Error()))
		}
		select {
		case <-ctx.Done():
			log.Info("worker stopped")
			return nil
		case <-ticker.C:
		}
	}
}

func tick(ctx context.Context, db *pg.DB, pool *pgxpool.Pool, escalator *workapp.Escalator, outbox *workpg.OutboxRepository, log *slog.Logger) error {
	tenants, err := listActiveTenants(ctx, pool)
	if err != nil {
		return err
	}
	for _, tenantID := range tenants {
		warned, breached, err := escalator.ProcessTenant(ctx, tenantID, 100)
		if err != nil {
			log.Error("escalation failed", slog.String("tenant_id", tenantID.String()), slog.String("error", err.Error()))
			continue
		}
		if warned+breached > 0 {
			log.Info("escalation", slog.String("tenant_id", tenantID.String()),
				slog.Int("warned", warned), slog.Int("breached", breached))
		}
		if err := drainOutbox(ctx, db, outbox, tenantID, log); err != nil {
			log.Error("outbox drain failed", slog.String("tenant_id", tenantID.String()), slog.String("error", err.Error()))
		}
	}
	return nil
}

func listActiveTenants(ctx context.Context, pool *pgxpool.Pool) ([]uuid.UUID, error) {
	rows, err := pool.Query(ctx, `SELECT id FROM tenants WHERE status = 'active' ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list tenants: %w", err)
	}
	defer rows.Close()
	var out []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func drainOutbox(ctx context.Context, db *pg.DB, outbox *workpg.OutboxRepository, tenantID uuid.UUID, log *slog.Logger) error {
	return db.WithinTenantTx(ctx, tenantID, func(ctx context.Context) error {
		events, err := outbox.ListPending(ctx, 100)
		if err != nil {
			return err
		}
		now := time.Now().UTC()
		for _, ev := range events {
			log.Info("outbox event",
				slog.String("tenant_id", tenantID.String()),
				slog.String("event_id", ev.ID.String()),
				slog.String("type", ev.EventType),
				slog.String("payload", string(ev.Payload)),
			)
			if err := outbox.MarkProcessed(ctx, ev.ID, now); err != nil {
				return err
			}
		}
		return nil
	})
}
