package postgres_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg/pgtest"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/adapter/postgres"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

var ctx = context.Background()

func seedUser(t *testing.T, db *pg.DB, tenantID uuid.UUID) uuid.UUID {
	t.Helper()
	id := uuid.New()
	now := time.Now().UTC()
	err := db.WithinTenantTx(ctx, tenantID, func(ctx context.Context) error {
		q, err := db.TenantQuerier(ctx)
		if err != nil {
			return err
		}
		_, err = q.Exec(ctx, `INSERT INTO users
			(id, tenant_id, email, full_name, status, password_hash, must_change_password, created_at, updated_at)
			VALUES ($1,$2,$3,'Test Manager','active','hash',false,$4,$4)`,
			id, tenantID, id.String()+"@example.test", now)
		return err
	})
	if err != nil {
		t.Fatalf("seed user: %v", err)
	}
	return id
}

func seedRegion(t *testing.T, db *pg.DB, tenantID uuid.UUID) scope.Path {
	t.Helper()
	sectorID, regionID := uuid.New(), uuid.New()
	now := time.Now().UTC()
	err := db.WithinTenantTx(ctx, tenantID, func(ctx context.Context) error {
		q, err := db.TenantQuerier(ctx)
		if err != nil {
			return err
		}
		if _, err := q.Exec(ctx, `INSERT INTO sectors (id, tenant_id, name, code, created_at, updated_at)
			VALUES ($1,$2,'Arafat','ARF',$3,$3)`, sectorID, tenantID, now); err != nil {
			return err
		}
		_, err = q.Exec(ctx, `INSERT INTO regions (id, tenant_id, sector_id, name, code, country_code, created_at, updated_at)
			VALUES ($1,$2,$3,'Iraq','IRQ','IQ',$4,$4)`, regionID, tenantID, sectorID, now)
		return err
	})
	if err != nil {
		t.Fatalf("seed region: %v", err)
	}
	return scope.Path{SectorID: sectorID, RegionID: regionID}
}

func makeIssue(t *testing.T, tenantID, reporterID uuid.UUID, path scope.Path, title, severity string) *domain.Issue {
	t.Helper()
	now := time.Now().UTC()
	iss, err := domain.CreateIssue(
		uuid.New(), tenantID, reporterID, title, "details", severity, "",
		path, "ARF-IRQ-C01-T001", uuid.Nil,
		[]domain.Attachment{{
			ID: uuid.New(), TenantID: tenantID,
			ObjectKey: "tenants/" + tenantID.String() + "/media/photos/a.jpg", ContentType: "image/jpeg",
			UploadedBy: reporterID, CreatedAt: now,
		}},
		nil, now,
	)
	if err != nil {
		t.Fatalf("CreateIssue: %v", err)
	}
	iss.MarkClassificationManual()
	return iss
}

func TestIssueAndClassificationRoundTripAndFilters(t *testing.T) {
	db := pg.NewDB(pgtest.App(t))
	issues := postgres.NewIssueRepository(db)
	log := postgres.NewClassificationLog(db)

	tenantA := pgtest.NewTenant(t)
	tenantB := pgtest.NewTenant(t)
	userA := seedUser(t, db, tenantA)
	pathA := seedRegion(t, db, tenantA)

	iss1 := makeIssue(t, tenantA, userA, pathA, "AC broken", domain.SeverityHigh)
	iss2 := makeIssue(t, tenantA, userA, pathA, "Pipe leaking", domain.SeverityNormal)

	if err := db.WithinTenantTx(ctx, tenantA, func(ctx context.Context) error {
		if err := issues.Insert(ctx, iss1); err != nil {
			return err
		}
		if err := issues.Insert(ctx, iss2); err != nil {
			return err
		}
		now := time.Now().UTC()
		if err := iss1.ApplyHumanClassification(domain.CategoryHVAC, domain.SeverityCritical, "verified", now); err != nil {
			return err
		}
		if err := issues.Update(ctx, iss1); err != nil {
			return err
		}
		return log.Append(ctx, domain.ClassificationRecord{
			ID: uuid.New(), TenantID: tenantA, IssueID: iss1.ID,
			Source: domain.ClassSourceHuman, Category: iss1.Category, Severity: iss1.TriageSeverity,
			Note: "verified", ActorID: userA, CreatedAt: now,
		})
	}); err != nil {
		t.Fatalf("setup: %v", err)
	}

	// Filter by classification state and category.
	if err := db.WithinTenantTx(ctx, tenantA, func(ctx context.Context) error {
		reviewed, _, err := issues.List(ctx, app.IssueFilter{Classification: domain.ClassReviewed})
		if err != nil {
			return err
		}
		if len(reviewed) != 1 || reviewed[0].ID != iss1.ID || reviewed[0].Category != domain.CategoryHVAC {
			t.Fatalf("reviewed filter = %+v", reviewed)
		}

		hvac, _, err := issues.List(ctx, app.IssueFilter{Category: domain.CategoryHVAC})
		if err != nil {
			return err
		}
		if len(hvac) != 1 || hvac[0].ID != iss1.ID {
			t.Fatalf("category filter = %+v", hvac)
		}

		manual, _, err := issues.List(ctx, app.IssueFilter{Classification: domain.ClassManual})
		if err != nil {
			return err
		}
		if len(manual) != 1 || manual[0].ID != iss2.ID {
			t.Fatalf("manual filter = %+v", manual)
		}

		hist, err := log.List(ctx, iss1.ID)
		if err != nil {
			return err
		}
		if len(hist) != 1 || hist[0].Category != domain.CategoryHVAC || hist[0].ActorID != userA {
			t.Fatalf("history = %+v", hist)
		}
		return nil
	}); err != nil {
		t.Fatalf("queries: %v", err)
	}

	// Tenant B sees nothing (RLS isolation).
	if err := db.WithinTenantTx(ctx, tenantB, func(ctx context.Context) error {
		if _, err := issues.FindByID(ctx, iss1.ID); !errors.Is(err, domain.ErrIssueNotFound) {
			t.Fatalf("tenant B saw tenant A issue: %v", err)
		}
		hist, err := log.List(ctx, iss1.ID)
		if err != nil {
			return err
		}
		if len(hist) != 0 {
			t.Fatalf("tenant B saw tenant A history: %+v", hist)
		}
		return nil
	}); err != nil {
		t.Fatalf("rls check: %v", err)
	}
}

func TestClassificationHistoryIsAppendOnlyForAPIRole(t *testing.T) {
	db := pg.NewDB(pgtest.App(t))
	issues := postgres.NewIssueRepository(db)
	log := postgres.NewClassificationLog(db)

	tenant := pgtest.NewTenant(t)
	user := seedUser(t, db, tenant)
	path := seedRegion(t, db, tenant)
	iss := makeIssue(t, tenant, user, path, "Light out", domain.SeverityLow)

	if err := db.WithinTenantTx(ctx, tenant, func(ctx context.Context) error {
		if err := issues.Insert(ctx, iss); err != nil {
			return err
		}
		return log.Append(ctx, domain.ClassificationRecord{
			ID: uuid.New(), TenantID: tenant, IssueID: iss.ID,
			Source: domain.ClassSourceHuman, Category: domain.CategoryLighting, Severity: domain.SeverityLow,
			Note: "initial", ActorID: user, CreatedAt: time.Now().UTC(),
		})
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	for name, stmt := range map[string]string{
		"update": "UPDATE qms_issue_classifications SET note = 'tampered'",
		"delete": "DELETE FROM qms_issue_classifications",
	} {
		err := db.WithinTenantTx(ctx, tenant, func(ctx context.Context) error {
			q, err := db.TenantQuerier(ctx)
			if err != nil {
				return err
			}
			_, err = q.Exec(ctx, stmt)
			return err
		})
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
			t.Errorf("%s: got %v, want insufficient_privilege (42501)", name, err)
		}
	}
}
