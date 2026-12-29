package postgres_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/pilgrim/adapter/postgres"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/pilgrim/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg/pgtest"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

func TestPilgrimSessionGuidesRequestsAndRLS(t *testing.T) {
	db := pg.NewDB(pgtest.App(t))
	tenantA := pgtest.NewTenant(t)
	tenantB := pgtest.NewTenant(t)
	ctx := context.Background()

	repo := postgres.NewRepository(db)
	now := time.Now().UTC().Truncate(time.Second)

	// Seed a user and a QR label in tenant A.
	staffID := uuid.New()
	qrLabelID := uuid.New()
	tentID := uuid.New()
	if err := db.WithinTenantTx(ctx, tenantA, func(ctx context.Context) error {
		q, err := db.TenantQuerier(ctx)
		if err != nil {
			return err
		}
		if _, err := q.Exec(ctx, `
			INSERT INTO users (id, tenant_id, email, full_name, password_hash, status, must_change_password, created_at, updated_at)
			VALUES ($1, $2, 'staff@a.test', 'Staff A', 'hash', 'active', false, now(), now())`,
			staffID, tenantA); err != nil {
			return err
		}
		_, err = q.Exec(ctx, `
			INSERT INTO qr_labels (id, tenant_id, token, purpose, subject_kind, subject_id, tent_id, place_code, label_text, payload_url, object_key, created_by, created_at)
			VALUES ($1, $2, 'sofa_tok_12345678901234567890', 'tent_sofa', 'tent', $3, $3, 'MINA-C01-T001', 'Tent 001 Sofa', 'https://example.test/q', '', $4, now())`,
			qrLabelID, tenantA, tentID, staffID)
		return err
	}); err != nil {
		t.Fatalf("seed tenantA: %v", err)
	}

	// Create session, guide, and request in tenant A.
	sess := &domain.Session{
		ID: uuid.New(), TenantID: tenantA, QRLabelID: qrLabelID,
		Path: scope.Path{TentID: tentID}, TentID: tentID, PlaceCode: "MINA-C01-T001",
		ExpiresAt: now.Add(24 * time.Hour),
	}
	tokenHash := "sha256_test_hash_pilgrim_session_1"

	if err := db.WithinTenantTx(ctx, tenantA, func(ctx context.Context) error {
		// The event goes into the same transaction as the request, so it must not fail.
		if err := repo.Insert(ctx, tenantA, "pilgrim.request.created", map[string]any{"place_code": sess.PlaceCode}, now); err != nil {
			return err
		}
		if err := repo.InsertSession(ctx, sess, tokenHash, now); err != nil {
			return err
		}
		g, err := domain.NewGuide(uuid.New(), tenantA, staffID, nil, "schedule", "ar", "أوقات الوجبات", "07:00 - 09:00", 1, now)
		if err != nil {
			return err
		}
		if err := repo.InsertGuide(ctx, g); err != nil {
			return err
		}
		req, err := domain.NewRequest(uuid.New(), sess, "water", "Cold water please", now)
		if err != nil {
			return err
		}
		if err := repo.InsertRequest(ctx, req); err != nil {
			return err
		}

		guides, err := repo.ListGuides(ctx, nil, "ar", true)
		if err != nil || len(guides) != 1 {
			t.Fatalf("expected 1 guide, got %d err=%v", len(guides), err)
		}
		reqs, err := repo.ListRequestsBySession(ctx, sess.ID)
		if err != nil || len(reqs) != 1 {
			t.Fatalf("expected 1 request, got %d err=%v", len(reqs), err)
		}
		return nil
	}); err != nil {
		t.Fatalf("tenantA ops: %v", err)
	}

	// Resolve session outside tenant tx via SECURITY DEFINER function.
	resolved, err := repo.ResolveSession(ctx, tokenHash)
	if err != nil || resolved == nil || resolved.TenantID != tenantA || resolved.TentID != tentID {
		t.Fatalf("resolve session failed: resolved=%+v err=%v", resolved, err)
	}

	// RLS isolation: tenant B sees zero guides and zero requests.
	if err := db.WithinTenantTx(ctx, tenantB, func(ctx context.Context) error {
		guides, err := repo.ListGuides(ctx, nil, "", false)
		if err != nil {
			return err
		}
		if len(guides) != 0 {
			t.Fatalf("tenantB should see 0 guides, got %d", len(guides))
		}
		reqs, err := repo.ListRequests(ctx, "", 10)
		if err != nil {
			return err
		}
		if len(reqs) != 0 {
			t.Fatalf("tenantB should see 0 requests, got %d", len(reqs))
		}
		return nil
	}); err != nil {
		t.Fatalf("tenantB rls: %v", err)
	}
}
