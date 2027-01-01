// Command worker drains the transactional outbox, runs SLA escalation,
// promotes quarantined public QMS photos (magic bytes + full decode, EXIF
// stripped).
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
	identitypg "github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/adapter/postgres"
	identityapp "github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/media/adapter/storebridge"
	mediaapp "github.com/omeryilmazbusiness/hajj-cc-be/internal/media/app"
	notifypg "github.com/omeryilmazbusiness/hajj-cc-be/internal/notify/adapter/postgres"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/notify/adapter/webpush"
	notifyapp "github.com/omeryilmazbusiness/hajj-cc-be/internal/notify/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/alarm"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/config"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/objectstore"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/adapter/mediaupload"
	qmspg "github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/adapter/postgres"
	qmsapp "github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/app"
	workpg "github.com/omeryilmazbusiness/hajj-cc-be/internal/work/adapter/postgres"
	workapp "github.com/omeryilmazbusiness/hajj-cc-be/internal/work/app"
)

// verifyBatch bounds how many pending public reports one tenant verifies per tick.
const verifyBatch = 25

// quarantineTTL is how long an abandoned quarantine upload may stay in media/temp/.
const quarantineTTL = 24 * time.Hour

// sweepEvery bounds how often the worker scans S3 for expired quarantine uploads.
const sweepEvery = 10 * time.Minute

// sweepLimit bounds how many expired uploads of one tenant go at once.
const sweepLimit = 20_000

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
	cfg, err := config.LoadWorker(os.Getenv)
	if err != nil {
		return err
	}

	pool, err := pg.Connect(ctx, cfg.DatabaseURL, cfg.DBMaxConns)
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
	qms := qmsapp.NewIssues(db, issuesRepo, nil, nil, nil, qmspg.NewOutbox(db), auditLog, time.Now).
		WithReportCaps(qmsapp.ReportCaps(cfg.ReportCaps))

	w := &worker{
		db: db, pool: pool, escalator: escalator, outbox: outbox,
		qms: qms, issues: issuesRepo, log: log, bell: newBell(cfg, log),
	}

	if cfg.SecretsKey != "" && cfg.PushContact != "" {
		keys, err := webpush.KeysFrom(cfg.SecretsKey)
		if err != nil {
			return err
		}
		store := notifypg.NewStore(db)
		w.announcer = notifyapp.NewAnnouncer(store, nextAbove{identitypg.NewUserRepository(db)}, store, time.Now)
		w.courier = notifyapp.NewCourier(db, store, webpush.New(keys, cfg.PushContact, nil, time.Now), time.Now)
		log.Info("phone notifications enabled")
	} else {
		log.Warn("phone notifications disabled: they need SECRETS_KEY and the address of the web app")
	}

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
		bridge := mediaupload.Bridge{Uploads: uploads}
		w.promoter = bridge
		w.sweeper = s3
		log.Info("qms quarantine promoter and temp sweeper enabled")

	} else {
		log.Warn("object store disabled: pending QMS verification will not promote")
	}

	log.Info("worker started", slog.Duration("interval", cfg.Interval))

	ticker := time.NewTicker(cfg.Interval)
	defer ticker.Stop()
	for {
		if err := w.tick(ctx); err != nil {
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

// worker holds the dependencies of one tick. promoter is nil when the bucket is disabled.
type worker struct {
	db        *pg.DB
	pool      *pgxpool.Pool
	escalator *workapp.Escalator
	outbox    *workpg.OutboxRepository
	qms       *qmsapp.Issues
	issues    *qmspg.IssueRepository
	promoter  qmsapp.MediaPromoter
	announcer *notifyapp.Announcer
	courier   *notifyapp.Courier
	sweeper   *objectstore.S3
	lastSweep time.Time
	log       *slog.Logger
	bell      *alarm.Bell
	ticks     int
}

func (w *worker) tick(ctx context.Context) error {
	tenants, err := listActiveTenants(ctx, w.pool)
	if err != nil {
		return err
	}
	sweep := w.sweeper != nil && time.Since(w.lastSweep) >= sweepEvery
	watch := w.ticks%watchTicks == 0
	w.ticks++
	for _, tenantID := range tenants {
		w.processTenant(ctx, tenantID, sweep)
		if watch {
			w.watch(ctx, tenantID)
		}
	}
	if sweep {
		w.lastSweep = time.Now().UTC()
	}
	return nil
}

// processTenant runs every per-tenant job. A failure in one job is logged and
// never stops the others or the other tenants.
func (w *worker) processTenant(ctx context.Context, tenantID uuid.UUID, sweep bool) {
	id := slogTenant(tenantID)

	warned, breached, err := w.escalator.ProcessTenant(ctx, tenantID, 100)
	if err != nil {
		w.log.Error("escalation failed", id, slog.String("error", err.Error()))
	} else if warned+breached > 0 {
		w.log.Info("escalation", id, slog.Int("warned", warned), slog.Int("breached", breached))
	}

	if w.promoter != nil {
		if err := w.verifyPending(ctx, tenantID); err != nil {
			w.log.Error("qms verify failed", id, slog.String("error", err.Error()))
		}
	}

	if sweep {
		prefix := "tenants/" + tenantID.String() + "/media/temp/"
		swept, err := w.sweeper.DeleteOlderThan(ctx, prefix, time.Now().UTC().Add(-quarantineTTL), sweepLimit)
		if err != nil {
			w.log.Error("quarantine sweep failed", id, slog.String("error", err.Error()))
		} else {
			if swept.Deleted > 0 {
				w.log.Info("quarantine sweep", id, slog.Int("deleted", swept.Deleted))
			}
			w.watchStorage(ctx, tenantID, swept.Kept, swept.KeptBytes)
		}
	}

	if err := w.drainOutbox(ctx, tenantID); err != nil {
		w.log.Error("outbox drain failed", id, slog.String("error", err.Error()))
	}

	if w.courier != nil {
		sent, err := w.courier.Deliver(ctx, tenantID)
		if sent.Delivered+sent.Dropped+sent.Later > 0 {
			w.log.Info("phone notifications", id, slog.Int("delivered", sent.Delivered), slog.Int("dropped", sent.Dropped), slog.Int("later", sent.Later))
		}
		if sent.Last != nil {
			w.log.Warn("phone notification failed", id, slog.String("error", sent.Last.Error()))
		}
		if err != nil {
			w.log.Error("phone notifications failed", id, slog.String("error", err.Error()))
		}
	}
}

// nextAbove tells the notifications who is next above somebody.
type nextAbove struct{ users *identitypg.UserRepository }

func (n nextAbove) NextAbove(ctx context.Context, userID uuid.UUID) ([]uuid.UUID, error) {
	found, err := n.users.ListSuperiors(ctx, userID)
	if err != nil {
		return nil, err
	}
	return identityapp.Nearest(found), nil
}

func slogTenant(tenantID uuid.UUID) slog.Attr {
	return slog.String("tenant_id", tenantID.String())
}

func (w *worker) verifyPending(ctx context.Context, tenantID uuid.UUID) error {
	var pendingIDs []uuid.UUID
	err := w.db.WithinTenantTx(ctx, tenantID, func(ctx context.Context) error {
		pending, err := w.issues.ListPendingVerification(ctx, time.Now().UTC(), verifyBatch)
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
		out, err := w.qms.VerifyPending(ctx, tenantID, id, w.promoter, w.issues)
		if err != nil {
			w.log.Error("verify issue", slog.String("issue_id", id.String()), slog.String("error", err.Error()))
			continue
		}
		if out != nil {
			w.log.Info("qms verification",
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

func (w *worker) drainOutbox(ctx context.Context, tenantID uuid.UUID) error {
	return w.db.WithinTenantTx(ctx, tenantID, func(ctx context.Context) error {
		events, err := w.outbox.ListPending(ctx, 100)
		if err != nil {
			return err
		}
		now := time.Now().UTC()
		for _, ev := range events {
			w.log.Info("outbox event",
				slog.String("tenant_id", tenantID.String()),
				slog.String("event_id", ev.ID.String()),
				slog.String("type", ev.EventType),
				slog.String("payload", string(ev.Payload)),
			)
			if w.announcer != nil {
				if err := w.announcer.Tell(ctx, tenantID, notifyapp.Event{Type: ev.EventType, Payload: ev.Payload}); err != nil {
					return fmt.Errorf("tell about %s: %w", ev.EventType, err)
				}
			}
			if err := w.outbox.MarkProcessed(ctx, ev.ID, now); err != nil {
				return err
			}
		}
		return nil
	})
}
