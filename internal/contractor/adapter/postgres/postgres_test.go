package postgres_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/contractor/adapter/postgres"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/contractor/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg/pgtest"
)

var ctx = context.Background()

func seedContractorAndUser(t *testing.T, db *pg.DB, tenantID uuid.UUID) (contractorID, userID uuid.UUID) {
	t.Helper()
	contractorID, userID = uuid.New(), uuid.New()
	now := time.Now().UTC()
	err := db.WithinTenantTx(ctx, tenantID, func(ctx context.Context) error {
		q, err := db.TenantQuerier(ctx)
		if err != nil {
			return err
		}
		if _, err := q.Exec(ctx, `INSERT INTO contractors (id, tenant_id, name, status, created_at, updated_at)
			VALUES ($1,$2,'Al-Noor HVAC','active',$3,$3)`, contractorID, tenantID, now); err != nil {
			return err
		}
		_, err = q.Exec(ctx, `INSERT INTO users
			(id, tenant_id, email, full_name, status, password_hash, must_change_password, created_at, updated_at)
			VALUES ($1,$2,$3,'Contractor Admin','active','hash',false,$4,$4)`,
			userID, tenantID, userID.String()+"@alnoor.test", now)
		return err
	})
	if err != nil {
		t.Fatalf("seed contractor/user: %v", err)
	}
	return contractorID, userID
}

func TestContractorProfileContractsDocumentsMembersAndRLS(t *testing.T) {
	db := pg.NewDB(pgtest.App(t))
	repo := postgres.NewRepository(db)
	docs := postgres.NewDocumentRepository(db)

	tenantA := pgtest.NewTenant(t)
	tenantB := pgtest.NewTenant(t)
	cidA, userA := seedContractorAndUser(t, db, tenantA)
	now := time.Now().UTC()

	// 1. Profile upsert & load
	prof, err := domain.NewProfile(tenantA, cidA, domain.ProfileFields{
		LegalName: "Al-Noor HVAC LLC", RegistrationNo: "CR-40301", TaxID: "30001234",
		ContactName: "Khalid", ContactEmail: "khalid@alnoor.sa", ContactPhone: "+966501112233",
		Address: "Makkah", Notes: "Main HVAC vendor",
		TradeGroup: domain.TradeStructuresHVAC, Work: "Cooling", LicenceNo: "LIC-SA 1",
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.WithinTenantTx(ctx, tenantA, func(ctx context.Context) error {
		return repo.Save(ctx, prof)
	}); err != nil {
		t.Fatalf("save profile: %v", err)
	}

	// 2. Contract insert + duplicate check
	c1, err := domain.NewContract(uuid.New(), tenantA, cidA, uuid.Nil,
		"CNT-01", "Season 2026 HVAC", domain.ContractActive,
		now, now.AddDate(0, 2, 0), 250000, "SAR", "Camp 1", now)
	if err != nil {
		t.Fatal(err)
	}
	cDup, _ := domain.NewContract(uuid.New(), tenantA, cidA, uuid.Nil,
		"cnt-01", "Duplicate", domain.ContractDraft,
		now, now.AddDate(0, 1, 0), 100, "SAR", "", now)

	if err := db.WithinTenantTx(ctx, tenantA, func(ctx context.Context) error {
		return repo.Insert(ctx, c1)
	}); err != nil {
		t.Fatalf("insert contract: %v", err)
	}
	if err := db.WithinTenantTx(ctx, tenantA, func(ctx context.Context) error {
		return repo.Insert(ctx, cDup)
	}); !errors.Is(err, domain.ErrContractDuplicate) {
		t.Fatalf("duplicate contract: got %v, want ErrContractDuplicate", err)
	}

	// 3. Document expiring in 10 days
	exp := now.AddDate(0, 0, 10)
	doc, err := domain.NewDocument(uuid.New(), tenantA, cidA, userA,
		domain.DocInsurance, "Insurance 2026", "tenants/"+tenantA.String()+"/media/docs/ins.pdf",
		"application/pdf", &exp, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.WithinTenantTx(ctx, tenantA, func(ctx context.Context) error {
		if err := docs.Insert(ctx, doc); err != nil {
			return err
		}
		return repo.Add(ctx, tenantA, cidA, userA, now)
	}); err != nil {
		t.Fatalf("doc/member: %v", err)
	}

	// 4. Verify KPI, members, and reads in Tenant A
	if err := db.WithinTenantTx(ctx, tenantA, func(ctx context.Context) error {
		gotP, ok, err := repo.Load(ctx, cidA)
		if err != nil || !ok || gotP.LegalName != "Al-Noor HVAC LLC" {
			t.Fatalf("load profile: %+v, %v, %v", gotP, ok, err)
		}
		kpi, err := repo.KPI(ctx, cidA, now)
		if err != nil {
			return err
		}
		if kpi.ActiveContracts != 1 || kpi.ExpiringDocuments30d != 1 {
			t.Fatalf("unexpected KPI: %+v", kpi)
		}
		isMem, err := repo.IsMember(ctx, cidA, userA)
		if err != nil || !isMem {
			t.Fatalf("IsMember = %v, %v", isMem, err)
		}
		linked, err := repo.ListContractorsForUser(ctx, userA)
		if err != nil || len(linked) != 1 || linked[0].ID != cidA {
			t.Fatalf("ListContractorsForUser = %+v, %v", linked, err)
		}
		return nil
	}); err != nil {
		t.Fatalf("verify tenant A: %v", err)
	}

	// 5. RLS isolation: Tenant B sees nothing of Tenant A
	if err := db.WithinTenantTx(ctx, tenantB, func(ctx context.Context) error {
		if _, err := repo.FindContractor(ctx, cidA); !errors.Is(err, domain.ErrContractorNotFound) {
			t.Fatalf("tenant B saw contractor A: %v", err)
		}
		if _, ok, err := repo.Load(ctx, cidA); err != nil || ok {
			t.Fatalf("tenant B saw profile A: %v, %v", ok, err)
		}
		if list, err := repo.List(ctx, cidA); err != nil || len(list) != 0 {
			t.Fatalf("tenant B saw contracts A: %+v, %v", list, err)
		}
		if dlist, err := docs.List(ctx, cidA); err != nil || len(dlist) != 0 {
			t.Fatalf("tenant B saw docs A: %+v, %v", dlist, err)
		}
		return nil
	}); err != nil {
		t.Fatalf("rls check: %v", err)
	}
}
