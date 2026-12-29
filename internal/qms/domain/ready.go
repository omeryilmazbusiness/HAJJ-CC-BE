package domain

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
)

const maxReadyName = 40

var (
	// ReadyItems are the things in a tent that ready issues are kept for.
	ReadyItems = []string{
		"ac_unit", "water_point", "power_socket", "ceiling_light", "fire_extinguisher", "smoke_detector",
		"fan", "screen", "speaker", "mosquito_trap", "fridge", "cooker", "toilet", "shower", "basin",
		"bunk_bed", "sofa_bed", "bedding", "carpet", "shoe_shelf", "small_bin", "large_bin", "door", "tent_cover",
	}

	readyIcon = regexp.MustCompile(`^[a-z][a-z0-9-]{0,39}$`)

	ErrReadyIssueInvalid   = apperr.Invalid("qms_ready_issue_invalid", "Ready issue data is invalid.")
	ErrReadyIssueNotFound  = apperr.NotFound("qms_ready_issue_not_found", "Ready issue not found.")
	ErrReadyIssueExists    = apperr.Conflict("qms_ready_issue_exists", "A ready issue with this id already exists.")
	ErrReadyIssueNameTaken = apperr.Conflict("qms_ready_issue_name_taken", "This thing already has a ready issue with this name.")
)

// ReadyIssue is one likely problem of one kind of thing, prepared so that a
// person who scans its sticker reports it with one tap.
type ReadyIssue struct {
	ID        uuid.UUID
	TenantID  uuid.UUID
	Item      string
	Name      string
	NameAR    string
	Icon      string // name of the drawing on the button
	Severity  string
	CreatedBy uuid.UUID
	CreatedAt time.Time
	UpdatedAt time.Time
}

func NewReadyIssue(id, tenantID, by uuid.UUID, item, name, nameAR, icon, severity string, now time.Time) (*ReadyIssue, error) {
	now = now.UTC()
	issue := &ReadyIssue{ID: id, TenantID: tenantID, Item: item, CreatedBy: by, CreatedAt: now}
	if err := issue.Update(name, nameAR, icon, severity, now); err != nil {
		return nil, err
	}
	return issue, nil
}

// Update replaces everything but the thing it belongs to. Without an Arabic name
// the English one stands in, so the button is never empty.
func (x *ReadyIssue) Update(name, nameAR, icon, severity string, now time.Time) error {
	name, nameAR = strings.TrimSpace(name), strings.TrimSpace(nameAR)
	if nameAR == "" {
		nameAR = name
	}
	fields := map[string]string{}
	if !slices.Contains(ReadyItems, x.Item) {
		fields["item"] = "is not a thing that ready issues are kept for"
	}
	tooLong := fmt.Sprintf("must be at most %d characters", maxReadyName)
	if name == "" {
		fields["name"] = "required"
	} else if utf8.RuneCountInString(name) > maxReadyName {
		fields["name"] = tooLong
	}
	if utf8.RuneCountInString(nameAR) > maxReadyName {
		fields["name_ar"] = tooLong
	}
	if !readyIcon.MatchString(icon) {
		fields["icon"] = "must be the name of an icon"
	}
	if !slices.Contains(Severities, severity) {
		fields["severity"] = "must be low, normal, high or critical"
	}
	if len(fields) > 0 {
		return ErrReadyIssueInvalid.WithFields(fields)
	}
	x.Name, x.NameAR, x.Icon, x.Severity, x.UpdatedAt = name, nameAR, icon, severity, now.UTC()
	return nil
}
