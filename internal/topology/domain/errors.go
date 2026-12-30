// Package domain holds the rules of a company's organization: its seasons
// and the tree of sectors, regions, camps and tents.
//
// The tree is data. Nothing here knows what a company calls its sectors or
// how many it has; the code only knows the four levels and what a node of
// each level must look like.
package domain

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
)

var (
	ErrSeasonNotFound  = apperr.NotFound("season_not_found", "Season not found.")
	ErrSeasonInvalid   = apperr.Invalid("season_invalid", "Season data is invalid.")
	ErrSeasonYearTaken = apperr.Conflict("season_year_taken", "A season for this year already exists.")
	// ErrSeasonClosed protects history: what belongs to a closed season can
	// be read, never changed.
	ErrSeasonClosed        = apperr.Conflict("season_closed", "The season is closed and can no longer be changed.")
	ErrSeasonAlreadyActive = apperr.Conflict("season_already_active", "Another season is active. Close it first.")
	ErrSeasonTransition    = apperr.Conflict("season_transition_invalid", "The season cannot make this transition.")
	ErrSeasonInUse         = apperr.Conflict("season_in_use", "The season still has camps.")

	ErrSectorNotFound  = apperr.NotFound("sector_not_found", "Sector not found.")
	ErrSectorInvalid   = apperr.Invalid("sector_invalid", "Sector data is invalid.")
	ErrSectorNameTaken = apperr.Conflict("sector_name_taken", "A sector with this name already exists.")
	ErrSectorCodeTaken = apperr.Conflict("sector_code_taken", "A sector with this code already exists.")
	ErrSectorInUse     = apperr.Conflict("sector_in_use", "The sector still has regions, or people assigned to it.")

	ErrRegionNotFound  = apperr.NotFound("region_not_found", "Region not found.")
	ErrRegionInvalid   = apperr.Invalid("region_invalid", "Region data is invalid.")
	ErrRegionNameTaken = apperr.Conflict("region_name_taken", "The sector already has a region with this name.")
	ErrRegionCodeTaken = apperr.Conflict("region_code_taken", "The sector already has a region with this code.")
	ErrRegionInUse     = apperr.Conflict("region_in_use", "The region still has camps, or people assigned to it.")

	ErrCampNotFound    = apperr.NotFound("camp_not_found", "Camp not found.")
	ErrCampInvalid     = apperr.Invalid("camp_invalid", "Camp data is invalid.")
	ErrCampNameTaken   = apperr.Conflict("camp_name_taken", "The region already has a camp with this name in this season.")
	ErrCampNumberTaken = apperr.Conflict("camp_number_taken", "The region already has a camp with this number in this season.")
	ErrCampInUse       = apperr.Conflict("camp_in_use", "The camp still has tents, or people assigned to it.")

	// The place of a camp on the ground, and the tents on it.
	ErrCampPlaceInvalid = apperr.Invalid("camp_place_invalid", "The boundary of the camp is invalid.")
	ErrCampPlaceTaken   = apperr.Conflict("camp_place_taken", "The camp would lie over another camp.")
	ErrTentOutsideCamp  = apperr.Conflict("tent_outside_camp", "Tents would stand outside the boundary of the camp.")
	ErrTentsOverlap     = apperr.Conflict("tents_overlap", "Tents would stand on one another.")

	ErrTentNotFound    = apperr.NotFound("tent_not_found", "Tent not found.")
	ErrTentInvalid     = apperr.Invalid("tent_invalid", "Tent data is invalid.")
	ErrTentNameTaken   = apperr.Conflict("tent_name_taken", "The camp already has a tent with this name.")
	ErrTentCodeTaken   = apperr.Conflict("tent_code_taken", "A tent with this code already exists.")
	ErrTentNumberTaken = apperr.Conflict("tent_number_taken", "The camp already has a tent with this number.")
	ErrTentInUse       = apperr.Conflict("tent_in_use", "The tent still has people assigned to it.")
	// ErrTentImportInvalid reports every bad row of an import at once. An
	// import is all or nothing: one bad row stores no tent.
	ErrTentImportInvalid = apperr.Invalid("tent_import_invalid", "The import contains invalid tents. Nothing was imported.")
	// ErrTentItemsInvalid reports what is wrong with a list of things in tents.
	ErrTentItemsInvalid = apperr.Invalid("tent_items_invalid", "The list of what stands in the tent is invalid.")

	ErrContractorNotFound  = apperr.NotFound("contractor_not_found", "Contractor not found.")
	ErrContractorInvalid   = apperr.Invalid("contractor_invalid", "Contractor data is invalid.")
	ErrContractorNameTaken = apperr.Conflict("contractor_name_taken", "A contractor with this name already exists.")
	ErrContractorInUse     = apperr.Conflict("contractor_in_use", "The contractor is still assigned to tent components.")
	// ErrContractorInactive refuses assigning work to a contractor who has
	// been taken out of the directory of active firms.
	ErrContractorInactive = apperr.Conflict("contractor_inactive", "The contractor is inactive and cannot be assigned.")
)

const (
	minNameLength = 1
	maxNameLength = 80
	minCodeLength = 2
	maxCodeLength = 8
)

// cleanName trims a node's name and reports what is wrong with it, if
// anything. One character is enough: tents are often just numbered.
func cleanName(raw string) (name, problem string) {
	name = strings.TrimSpace(raw)
	if n := utf8.RuneCountInString(name); n < minNameLength || n > maxNameLength {
		return "", "must be between 1 and 80 characters"
	}
	return name, ""
}

// cleanPlaceCode normalises a short place code used in resolvable tent
// addresses: ARF, IRQ, MNA. Letters are upper-cased; length is bounded so
// the composed tent code stays speakable.
func cleanPlaceCode(raw string) (code, problem string) {
	code = strings.ToUpper(strings.TrimSpace(raw))
	if n := len(code); n < minCodeLength || n > maxCodeLength {
		return "", "must be between 2 and 8 characters"
	}
	for i, c := range []byte(code) {
		ok := c >= 'A' && c <= 'Z' || (i > 0 && c >= '0' && c <= '9')
		if !ok {
			return "", "must start with a letter and contain only A–Z and 0–9"
		}
	}
	return code, ""
}

// storable normalises a timestamp to what PostgreSQL stores (UTC, microsecond
// precision) so that a record equals itself after a round trip. The zero
// time stays zero: it means "never".
func storable(t time.Time) time.Time {
	if t.IsZero() {
		return time.Time{}
	}
	return t.UTC().Truncate(time.Microsecond)
}

// asInvalid returns the per-field messages of a validation error.
func asInvalid(err error) (fields map[string]string, ok bool) {
	e, ok := apperr.As(err)
	if !ok || e.Kind != apperr.KindInvalid {
		return nil, false
	}
	return e.Fields, true
}
