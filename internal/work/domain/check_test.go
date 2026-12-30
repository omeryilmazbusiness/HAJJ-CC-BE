package domain_test

import (
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/work/domain"
)

func TestNobodyChecksOwnWorkOrThatOfASuperior(t *testing.T) {
	me, boss, below := uuid.New(), uuid.New(), uuid.New()
	for name, c := range map[string]struct {
		did  []uuid.UUID
		want error
	}{
		"below me":           {[]uuid.UUID{below}, nil},
		"nobody named":       {nil, nil},
		"my own":             {[]uuid.UUID{me}, domain.ErrCheckForbidden},
		"my boss's":          {[]uuid.UUID{boss}, domain.ErrCheckForbidden},
		"sent in by my boss": {[]uuid.UUID{below, boss}, domain.ErrCheckForbidden},
	} {
		if err := domain.EnsureMayCheck(me, []uuid.UUID{boss}, c.did); !errors.Is(err, c.want) {
			t.Errorf("%s: got %v, want %v", name, err, c.want)
		}
	}
}
