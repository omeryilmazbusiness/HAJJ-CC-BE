package domain_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/domain"
)

func TestNewReadyIssue(t *testing.T) {
	make := func(item, name, ar, icon, severity string) (*domain.ReadyIssue, error) {
		return domain.NewReadyIssue(uuid.New(), uuid.New(), uuid.New(), item, name, ar, icon, severity, time.Now())
	}
	got, err := make("ac_unit", "  Not cooling ", " ", "warm", "high")
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Not cooling" || got.NameAR != "Not cooling" {
		t.Errorf("names = %q, %q; want both trimmed, English standing in", got.Name, got.NameAR)
	}
	if _, err := make("ac_unit", strings.Repeat("م", 40), "", "no-water", "low"); err != nil {
		t.Errorf("40 letters that take two bytes each: %v", err)
	}
	for why, in := range map[string][5]string{
		"unknown item":     {"pillow", "Torn", "", "broken", "normal"},
		"no name":          {"carpet", " ", "ممزق", "broken", "normal"},
		"long name":        {"carpet", strings.Repeat("x", 41), "", "broken", "normal"},
		"long arabic name": {"carpet", "Torn", strings.Repeat("م", 41), "broken", "normal"},
		"icon with markup": {"carpet", "Torn", "", "<svg>", "normal"},
		"unknown severity": {"carpet", "Torn", "", "broken", "medium"},
	} {
		if _, err := make(in[0], in[1], in[2], in[3], in[4]); !errors.Is(err, domain.ErrReadyIssueInvalid) {
			t.Errorf("%s: err = %v, want ErrReadyIssueInvalid", why, err)
		}
	}
}
