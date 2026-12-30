package domain

import (
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	maxCampPeople = 1_000_000
	maxCampGround = 10_000_000
	maxSquare     = 20
)

// CampPlan is what the documents of the season say about a camp. Zero values
// mean "not known".
type CampPlan struct {
	Pilgrims       int    `json:"pilgrims"`
	OfficialPlaces int    `json:"official_places"`
	PackageClass   int    `json:"package_class"` // 1 is the best, 3 the plainest
	GroundM2       int    `json:"ground_m2"`
	Square         string `json:"square"`    // of the site plan, e.g. 117C
	Transport      string `json:"transport"` // regular or shuttle buses
	BuiltBy        string `json:"built_by"`  // kidana or contractor
	HandoverPaper  bool   `json:"handover_paper"`
}

// SetPlan replaces the plan of the camp.
func (c *Camp) SetPlan(p CampPlan, now time.Time) error {
	fields := map[string]string{}
	within := func(field string, value, limit int) {
		if value < 0 || value > limit {
			fields[field] = fmt.Sprintf("must be between 0 and %d", limit)
		}
	}
	within("pilgrims", p.Pilgrims, maxCampPeople)
	within("official_places", p.OfficialPlaces, maxCampPeople)
	within("package_class", p.PackageClass, 3)
	within("ground_m2", p.GroundM2, maxCampGround)
	p.Square = strings.TrimSpace(p.Square)
	if utf8.RuneCountInString(p.Square) > maxSquare || strings.ContainsFunc(p.Square, unicode.IsControl) {
		fields["square"] = fmt.Sprintf("must be at most %d characters", maxSquare)
	}
	if p.Transport != "" && p.Transport != "regular" && p.Transport != "shuttle" {
		fields["transport"] = "must be regular or shuttle"
	}
	if p.BuiltBy != "" && p.BuiltBy != "kidana" && p.BuiltBy != "contractor" {
		fields["built_by"] = "must be kidana or contractor"
	}
	if len(fields) > 0 {
		return ErrCampInvalid.WithFields(fields)
	}
	c.Plan, c.UpdatedAt = p, storable(now)
	return nil
}
