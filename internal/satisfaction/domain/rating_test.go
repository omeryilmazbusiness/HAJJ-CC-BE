package domain

import (
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

func TestNewRating(t *testing.T) {
	camp := scope.Path{SectorID: uuid.New(), RegionID: uuid.New(), CampID: uuid.New()}
	region := scope.Path{SectorID: camp.SectorID, RegionID: camp.RegionID}
	for name, c := range map[string]struct {
		at      scope.Path
		score   int
		reasons []string
		code    string
		kept    []string
	}{
		"satisfied":                  {camp, 5, nil, "", []string{}},
		"a reason named twice":       {camp, 2, []string{"water", "food", "water"}, "", []string{"water", "food"}},
		"no such face":               {camp, 6, nil, "rating_invalid", nil},
		"nothing chosen":             {camp, 0, nil, "rating_invalid", nil},
		"an unknown reason":          {camp, 1, []string{"price"}, "rating_invalid", nil},
		"satisfied but with reasons": {camp, 4, []string{"water"}, "rating_invalid", nil},
		"nobody stays in a region":   {region, 5, nil, "rating_no_place", nil},
	} {
		r, err := NewRating(uuid.New(), uuid.New(), c.at, c.score, c.reasons, time.Now())
		if c.code != "" {
			if e, ok := apperr.As(err); !ok || e.Code != c.code {
				t.Errorf("%s: %v", name, err)
			}
			continue
		}
		if err != nil || !slices.Equal(r.Reasons, c.kept) {
			t.Errorf("%s: %+v %v", name, r, err)
		}
	}
}
