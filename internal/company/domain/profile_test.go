package domain_test

import (
	"errors"
	"testing"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/company/domain"
)

func TestNormalize(t *testing.T) {
	if err := domain.Unsaved("Emaar").Normalize(); err != nil {
		t.Fatalf("a company that only has a name: %v", err)
	}
	for name, spoil := range map[string]func(*domain.Profile){
		"name":            func(p *domain.Profile) { p.Name = " a " },
		"registration no": func(p *domain.Profile) { p.RegistrationNo = "123" },
		"vat":             func(p *domain.Profile) { p.VATNo = "100000000000003" },
		"country":         func(p *domain.Profile) { p.PhoneCountry = "sa" },
		"phone":           func(p *domain.Profile) { p.Phone = "+966" },
		"logo":            func(p *domain.Profile) { p.Logo = "https://example.test/logo.png" },
		"hours":           func(p *domain.Profile) { p.Limits.High = 0 },
		"warning":         func(p *domain.Profile) { p.WarnPercent = 100 },
	} {
		p := domain.Unsaved("Emaar")
		spoil(p)
		if err := p.Normalize(); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}
