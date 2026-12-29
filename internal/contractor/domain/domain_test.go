package domain_test

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/contractor/domain"
)

func TestNewProfileValidation(t *testing.T) {
	now := time.Now().UTC()
	p, err := domain.NewProfile(uuid.New(), uuid.New(), domain.ProfileFields{
		LegalName: "Al-Noor HVAC LLC", ContactEmail: "ops@alnoor.sa", Notes: "24/7 support",
		TradeGroup: domain.TradeStructuresHVAC, Work: " Cooling ", LicenceNo: "LIC-SA 1",
	}, now)
	if err != nil {
		t.Fatalf("valid profile: %v", err)
	}
	if p.LegalName != "Al-Noor HVAC LLC" || p.ContactEmail != "ops@alnoor.sa" || p.Work != "Cooling" {
		t.Fatalf("unexpected profile: %+v", p)
	}

	if _, err := domain.NewProfile(uuid.New(), uuid.New(), domain.ProfileFields{ContactEmail: "not-an-email"}, now); !errors.Is(err, domain.ErrProfileInvalid) {
		t.Fatalf("bad email: got %v, want ErrProfileInvalid", err)
	}
	if _, err := domain.NewProfile(uuid.New(), uuid.New(), domain.ProfileFields{TradeGroup: "tents"}, now); !errors.Is(err, domain.ErrProfileInvalid) {
		t.Fatalf("unknown group: got %v, want ErrProfileInvalid", err)
	}
}

func TestNewContractValidation(t *testing.T) {
	now := time.Now().UTC()
	start := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)

	c, err := domain.NewContract(uuid.New(), uuid.New(), uuid.New(), uuid.Nil,
		"CNT-2026-01", "Arafat HVAC Maintenance", domain.ContractActive,
		start, end, 500000, "sar", "All Camp 1 tents", now)
	if err != nil {
		t.Fatalf("valid contract: %v", err)
	}
	if c.Currency != "SAR" || c.Status != domain.ContractActive {
		t.Fatalf("unexpected contract: %+v", c)
	}

	if _, err := domain.NewContract(uuid.New(), uuid.New(), uuid.New(), uuid.Nil,
		"CNT-2026-02", "Bad dates", domain.ContractDraft,
		end, start, 0, "SAR", "", now); !errors.Is(err, domain.ErrContractInvalid) {
		t.Fatalf("ends before starts: got %v, want ErrContractInvalid", err)
	}

	if _, err := domain.NewContract(uuid.New(), uuid.New(), uuid.New(), uuid.Nil,
		"CNT-2026-03", "Bad money", domain.ContractDraft,
		start, end, -1, "SAR", "", now); !errors.Is(err, domain.ErrContractInvalid) {
		t.Fatalf("negative value: got %v, want ErrContractInvalid", err)
	}
}

func TestNewDocumentValidationAndExpiry(t *testing.T) {
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	yesterday := time.Date(2026, 6, 14, 0, 0, 0, 0, time.UTC)
	tomorrow := time.Date(2026, 6, 16, 0, 0, 0, 0, time.UTC)

	d1, err := domain.NewDocument(uuid.New(), uuid.New(), uuid.New(), uuid.New(),
		domain.DocInsurance, "Liability Policy", "tenants/x/media/docs/1.pdf", "application/pdf", &yesterday, now)
	if err != nil {
		t.Fatalf("valid doc: %v", err)
	}
	if !d1.Expired(now) {
		t.Fatal("expected yesterday document to be expired")
	}

	d2, err := domain.NewDocument(uuid.New(), uuid.New(), uuid.New(), uuid.New(),
		domain.DocLicense, "Safety License", "tenants/x/media/docs/2.pdf", "application/pdf", &tomorrow, now)
	if err != nil {
		t.Fatalf("valid doc2: %v", err)
	}
	if d2.Expired(now) {
		t.Fatal("expected tomorrow document to not be expired")
	}

	if _, err := domain.NewDocument(uuid.New(), uuid.New(), uuid.New(), uuid.New(),
		"unknown_kind", "Bad", "tenants/x/media/docs/3.pdf", "application/pdf", nil, now); !errors.Is(err, domain.ErrDocumentInvalid) {
		t.Fatalf("bad kind: got %v, want ErrDocumentInvalid", err)
	}
}
