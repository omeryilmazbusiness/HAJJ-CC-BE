// Package domain holds how pilgrims rate their stay.
package domain

import (
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

var (
	ErrInvalid = apperr.Invalid("rating_invalid", "The rating is invalid.")
	// ErrClosed refuses ratings outside the days of the season, when there are
	// no pilgrims in the camps.
	ErrClosed = apperr.Conflict("rating_closed", "Ratings are only taken during the season.")
	// ErrNoPlace refuses stickers above a camp: nobody stays in a region.
	ErrNoPlace = apperr.Invalid("rating_no_place", "Only a camp or something in it can be rated.")
)

const (
	worst, best = 1, 5
	// Satisfied is the lowest score that counts as satisfied: the share of the
	// two best of five is the usual measure of customer satisfaction (CSAT).
	Satisfied = 4
)

// reasons are what a pilgrim can name as in need of improvement.
var reasons = []string{"cooling", "cleanliness", "water", "food", "space", "staff"}

// Rating is what one pilgrim thinks of the stay. It says nothing about who.
type Rating struct {
	// ID is that of the scan session, which can hold one rating only.
	ID       uuid.UUID
	TenantID uuid.UUID
	Path     scope.Path
	Score    int
	Reasons  []string
	At       time.Time
}

// NewRating checks what was sent. Reasons are only asked of those who are not
// satisfied.
func NewRating(id, tenantID uuid.UUID, at scope.Path, score int, why []string, now time.Time) (*Rating, error) {
	if at.CampID == uuid.Nil {
		return nil, ErrNoPlace
	}
	fields := map[string]string{}
	if score < worst || score > best {
		fields["score"] = "must be between 1 and 5"
	}
	kept := []string{}
	for _, r := range why {
		if !slices.Contains(reasons, r) {
			fields["reasons"] = "must be cooling, cleanliness, water, food, space or staff"
		} else if !slices.Contains(kept, r) {
			kept = append(kept, r)
		}
	}
	if len(kept) > 0 && score >= Satisfied {
		fields["reasons"] = "must be empty for a score of 4 or 5"
	}
	if len(fields) > 0 {
		return nil, ErrInvalid.WithFields(fields)
	}
	return &Rating{ID: id, TenantID: tenantID, Path: at, Score: score, Reasons: kept, At: now.UTC().Truncate(time.Microsecond)}, nil
}

// Season is the one the figures belong to.
type Season struct {
	Year             int
	StartsOn, EndsOn time.Time
	// Open says that pilgrims can rate today.
	Open bool
}

// Camp is how often each score was given in a camp, the worst first, and how
// often each reason was named.
type Camp struct {
	SectorID, RegionID, CampID uuid.UUID
	Scores                     [best]int
	Reasons                    map[string]int
}

// Day is how many rated on one day in a sector, and how many of them were
// satisfied.
type Day struct {
	On                 time.Time
	SectorID           uuid.UUID
	Ratings, Satisfied int
}

// Summary is what the ratings of a season add up to.
type Summary struct {
	// Season is nil as long as the company has none.
	Season *Season
	Camps  []Camp
	Days   []Day
}
