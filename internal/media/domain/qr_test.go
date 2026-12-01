package domain_test

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/media/domain"
)

func TestComposeCodes(t *testing.T) {
	camp := domain.ComposeCampCode("arf", "irq", 1)
	if camp != "ARF-IRQ-C01" {
		t.Fatalf("camp = %q", camp)
	}
	asset := domain.ComposeAssetPlaceCode("ARF-IRQ-C01-T010", "ac-01")
	if asset != "ARF-IRQ-C01-T010/AC-01" {
		t.Fatalf("asset = %q", asset)
	}
}

func TestSiteAssetAndDefaultPurposes(t *testing.T) {
	place := domain.PlaceRef{
		SectorID: uuid.New(), RegionID: uuid.New(), CampID: uuid.New(), TentID: uuid.New(),
		TentCode: "ARF-IRQ-C01-T010", CampCode: "ARF-IRQ-C01", Name: "Tent 10",
		Audience: "private", Category: "pilgrim_accommodation",
	}
	a, err := domain.NewSiteAsset(uuid.New(), uuid.New(), place, domain.AssetACUnit, "ac-01", "AC unit 1", "", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if a.PlaceCode != "ARF-IRQ-C01-T010/AC-01" || a.LocalCode != "AC-01" {
		t.Fatalf("%+v", a)
	}
	purposes := domain.DefaultTentPurposes(place.Audience, place.Category)
	if len(purposes) != 2 || purposes[0] != domain.PurposeTentEntry || purposes[1] != domain.PurposeTentSofa {
		t.Fatalf("%v", purposes)
	}
	if got := domain.DefaultTentPurposes("public", "food"); len(got) != 1 || got[0] != domain.PurposeTentEntry {
		t.Fatalf("%v", got)
	}
}

func TestScanTokenEntropy(t *testing.T) {
	tok, err := domain.NewScanToken()
	if err != nil || len(tok) < 40 {
		t.Fatalf("token %q err %v", tok, err)
	}
	if strings.ContainsAny(tok, "+/=") {
		t.Fatalf("token should be raw URL-safe: %q", tok)
	}
}

func TestRejectBadLocalCode(t *testing.T) {
	place := domain.PlaceRef{TentID: uuid.New(), TentCode: "ARF-IRQ-C01-T001"}
	_, err := domain.NewSiteAsset(uuid.New(), uuid.New(), place, domain.AssetACUnit, "ac01", "x", "", time.Now())
	if err == nil {
		t.Fatal("expected invalid local code")
	}
}
