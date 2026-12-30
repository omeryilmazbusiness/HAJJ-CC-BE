package postgres_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/announcement/adapter/postgres"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/announcement/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/announcement/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg/pgtest"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

func TestTheSameIDPublishesOnce(t *testing.T) {
	db := pg.NewDB(pgtest.App(t))
	tenant := pgtest.NewTenant(t)
	repo := postgres.NewRepository(db)
	a, err := domain.New(uuid.New(), tenant, seedUser(t, db, tenant, "gm@a.test", "GM User"), "Gate 4", "Open", domain.PriorityNormal, domain.TargetDirect, scope.Path{}, nil, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []error{nil, domain.ErrAnnouncementExists} {
		err := db.WithinTenantTx(context.Background(), tenant, func(ctx context.Context) error { return repo.Insert(ctx, a) })
		if !errors.Is(err, want) {
			t.Fatalf("got %v, want %v", err, want)
		}
	}
}

func TestAnnouncementPublishFeedAcknowledgeAndRLS(t *testing.T) {
	db := pg.NewDB(pgtest.App(t))
	tenantA := pgtest.NewTenant(t)
	tenantB := pgtest.NewTenant(t)
	ctx := context.Background()

	publisher := seedUser(t, db, tenantA, "gpm@a.test", "GPM User")
	recipient := seedUser(t, db, tenantA, "amir@a.test", "Amir User")
	other := seedUser(t, db, tenantA, "other@a.test", "Other User")

	repo := postgres.NewRepository(db)
	now := time.Now().UTC().Truncate(time.Second)

	a, err := domain.New(uuid.New(), tenantA, publisher, "Heat Alert", "Check all water points before 14:00", domain.PriorityUrgent, domain.TargetDirect, scope.Path{}, nil, now)
	if err != nil {
		t.Fatalf("new announcement: %v", err)
	}
	if err := a.Publish(now); err != nil {
		t.Fatalf("publish: %v", err)
	}

	if err := db.WithinTenantTx(ctx, tenantA, func(ctx context.Context) error {
		if err := repo.Insert(ctx, a); err != nil {
			return err
		}
		if err := repo.AddRecipients(ctx, tenantA, a.ID, []uuid.UUID{recipient, other}); err != nil {
			return err
		}

		// The event goes into the same transaction, so it must not fail.
		if err := postgres.NewOutboxWriter(db).Insert(ctx, tenantA, "announcement.published", map[string]any{"announcement_id": a.ID}, now); err != nil {
			return err
		}

		// Recipient sees it unread in feed.
		feed, err := repo.FeedForUser(ctx, recipient, true, 10)
		if err != nil {
			return err
		}
		if len(feed) != 1 || feed[0].Announcement.ID != a.ID || feed[0].AcknowledgedAt != nil {
			t.Fatalf("expected 1 unread feed item, got %+v", feed)
		}

		// Acknowledge once, then verify idempotency.
		found, ack1, err := repo.Acknowledge(ctx, a.ID, recipient, now.Add(time.Minute))
		if err != nil || !found || ack1 == nil {
			t.Fatalf("ack1 failed: found=%v at=%v err=%v", found, ack1, err)
		}
		found2, ack2, err := repo.Acknowledge(ctx, a.ID, recipient, now.Add(5*time.Minute))
		if err != nil || !found2 || !ack2.Equal(*ack1) {
			t.Fatalf("ack2 should be idempotent: ack1=%v ack2=%v err=%v", ack1, ack2, err)
		}

		// Unread feed is now empty for recipient.
		unread, err := repo.FeedForUser(ctx, recipient, true, 10)
		if err != nil {
			return err
		}
		if len(unread) != 0 {
			t.Fatalf("expected 0 unread after ack, got %d", len(unread))
		}

		sum, err := repo.Summary(ctx, a.ID)
		if err != nil {
			return err
		}
		if sum.Total != 2 || sum.Acknowledged != 1 || sum.Pending != 1 {
			t.Fatalf("unexpected summary: %+v", sum)
		}

		recs, err := repo.ListRecipients(ctx, a.ID)
		if err != nil {
			return err
		}
		if len(recs) != 2 {
			t.Fatalf("expected 2 recipients, got %d", len(recs))
		}
		return nil
	}); err != nil {
		t.Fatalf("tenantA tx: %v", err)
	}

	// RLS isolation: tenant B sees nothing.
	if err := db.WithinTenantTx(ctx, tenantB, func(ctx context.Context) error {
		list, err := repo.List(ctx, app.ListFilter{Limit: 10})
		if err != nil {
			return err
		}
		if len(list) != 0 {
			t.Fatalf("tenantB should see 0 announcements, got %d", len(list))
		}
		return nil
	}); err != nil {
		t.Fatalf("tenantB tx: %v", err)
	}
}

func seedUser(t *testing.T, db *pg.DB, tenantID uuid.UUID, email, name string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if err := db.WithinTenantTx(context.Background(), tenantID, func(ctx context.Context) error {
		q, err := db.TenantQuerier(ctx)
		if err != nil {
			return err
		}
		_, err = q.Exec(ctx, `
			INSERT INTO users (id, tenant_id, email, full_name, password_hash, status, must_change_password, created_at, updated_at)
			VALUES ($1, $2, $3, $4, 'hash', 'active', false, now(), now())`,
			id, tenantID, email, name)
		return err
	}); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	return id
}
