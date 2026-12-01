// Command worker drains the transactional outbox, runs SLA escalation, and
// promotes quarantined public QMS photos (magic bytes + EXIF scrub).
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
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/media/adapter/storebridge"
	mediaapp "github.com/omeryilmazbusiness/hajj-cc-be/internal/media/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/config"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/objectstore"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/adapter/mediaupload"
	qmspg "github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/adapter/postgres"
	qmsapp "github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/app"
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
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		// Worker can run with a minimal env: fall back to DATABASE_URL only when Load fails
		// on Turnstile/Redis in production. Prefer full Load; if it fails for worker-only
		// reason, try direct connect.
		if os.Getenv("DATABASE_URL") == "" {
			return err
		}
		log.Warn("config load had issues; continuing with DATABASE_URL", slog.String("error", err.Error()))
	}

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

	issuesRepo := qmspg.NewIssueRepository(db)
	qmsIssues := qmsapp.NewIssues(db, issuesRepo, nil, nil, nil, qmspg.NewOutbox(db), auditLog, time.Now)
	var promoter qmsapp.MediaPromoter
	if cfg.ObjectStore.Enabled() {
		s3, err := objectstore.NewS3(objectstore.Config{
			Endpoint: cfg.ObjectStore.Endpoint, Region: cfg.ObjectStore.Region,
			Bucket: cfg.ObjectStore.Bucket, AccessKeyID: cfg.ObjectStore.AccessKeyID,
			SecretAccessKey: cfg.ObjectStore.SecretAccessKey, PathStyle: cfg.ObjectStore.PathStyle,
		})
		if err != nil {
			return fmt.Errorf("object store: %w", err)
		}
		uploads := mediaapp.NewUploads(storebridge.Bridge{Inner: s3}, cfg.ObjectStore.UploadTTL, cfg.ObjectStore.DownloadTTL, time.Now)
		promoter = mediaupload.Bridge{Uploads: uploads}
		log.Info("qms quarantine promoter enabled")
	} else {
		log.Warn("object store disabled: pending QMS verification will not promote")
	}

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
		if err := tick(ctx, db, pool, escalator, outbox, qmsIssues, issuesRepo, promoter, log); err != nil {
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

func tick(
	ctx context.Context, db *pg.DB, pool *pgxpool.Pool,
	escalator *workapp.Escalator, outbox *workpg.OutboxRepository,
	qms *qmsapp.Issues, issues *qmspg.IssueRepository, promoter qmsapp.MediaPromoter,
	log *slog.Logger,
) error {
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
		if promoter != nil {
			if err := verifyQMS(ctx, db, qms, issues, promoter, tenantID, log); err != nil {
				log.Error("qms verify failed", slog.String("tenant_id", tenantID.String()), slog.String("error", err.Error()))
			}
		}
		if err := drainOutbox(ctx, db, outbox, tenantID, log); err != nil {
			log.Error("outbox drain failed", slog.String("tenant_id", tenantID.String()), slog.String("error", err.Error()))
		}
	}
	return nil
}

func verifyQMS(
	ctx context.Context, db *pg.DB, qms *qmsapp.Issues, issues *qmspg.IssueRepository,
	promoter qmsapp.MediaPromoter, tenantID uuid.UUID, log *slog.Logger,
) error {
	var pendingIDs []uuid.UUID
	err := db.WithinTenantTx(ctx, tenantID, func(ctx context.Context) error {
		pending, err := issues.ListPendingVerification(ctx, 25)
		if err != nil {
			return err
		}
		for _, iss := range pending {
			pendingIDs = append(pendingIDs, iss.ID)
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, id := range pendingIDs {
		out, err := qms.VerifyPending(ctx, tenantID, id, promoter, issues)
		if err != nil {
			log.Error("verify issue", slog.String("issue_id", id.String()), slog.String("error", err.Error()))
			continue
		}
		if out != nil {
			log.Info("qms verification",
				slog.String("issue_id", out.ID.String()),
				slog.String("status", out.Status))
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
