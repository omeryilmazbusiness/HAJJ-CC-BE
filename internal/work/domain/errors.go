// Package domain holds the rules of work management: tasks, SLA profiles
// and the outbox events that must not be lost when something is published.
package domain

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
)

var (
	ErrTaskNotFound        = apperr.NotFound("task_not_found", "Task not found.")
	ErrTaskInvalid         = apperr.Invalid("task_invalid", "Task data is invalid.")
	ErrTaskExists          = apperr.Conflict("task_exists", "A task with this id already exists.")
	ErrTaskTransition      = apperr.Conflict("task_transition_invalid", "The task cannot make this transition.")
	ErrTaskClosed          = apperr.Conflict("task_closed", "The task is closed and can no longer be changed.")
	ErrEvidenceRequired    = apperr.Conflict("task_evidence_required", "At least one evidence attachment is required before ready-to-test.")
	ErrEvidenceInvalid     = apperr.Invalid("task_evidence_invalid", "Evidence data is invalid.")
	ErrEvidenceNotFound    = apperr.NotFound("task_evidence_not_found", "Evidence not found.")
	ErrUnitNotFound        = apperr.NotFound("task_unit_not_found", "Task unit not found.")
	ErrUnitInvalid         = apperr.Invalid("task_unit_invalid", "Task unit data is invalid.")
	ErrUnitsRequired       = apperr.Conflict("task_units_required", "This task covers multiple places; act on a specific unit.")
	ErrAckForbidden        = apperr.Forbidden("task_ack_forbidden", "Only the recipient can acknowledge this announcement.")
	ErrCheckForbidden      = apperr.Forbidden("task_check_forbidden", "Nobody checks their own work or that of somebody above them.")
	ErrAckInvalid          = apperr.Conflict("task_ack_invalid", "This task is not an announcement, or the unit cannot be acknowledged.")
	ErrRecipientsRequired  = apperr.Invalid("task_recipients_required", "Announcement tasks need at least one recipient.")
	ErrNoteInvalid         = apperr.Invalid("task_note_invalid", "The text is missing or too long.")
	ErrBatchNotFound       = apperr.NotFound("work_batch_not_found", "Work batch not found.")
	ErrBatchInvalid        = apperr.Invalid("work_batch_invalid", "Work batch data is invalid.")
	ErrAssigneeNotFound    = apperr.NotFound("assignee_not_found", "Assignee not found.")
	ErrSLAProfileNotFound  = apperr.NotFound("sla_profile_not_found", "SLA profile not found.")
	ErrSLAProfileInvalid   = apperr.Invalid("sla_profile_invalid", "SLA profile data is invalid.")
	ErrSLAProfileNameTaken = apperr.Conflict("sla_profile_name_taken", "An SLA profile with this name already exists.")
	ErrSLAProfileInUse     = apperr.Conflict("sla_profile_in_use", "The SLA profile is still used by tasks.")
	ErrScopeInvalid        = apperr.Invalid("task_scope_invalid", "The task scope is invalid.")
)

const (
	minTitleLength = 1
	maxTitleLength = 200
	maxDescLength  = 4000
	minNameLength  = 1
	maxNameLength  = 80
)

func cleanTitle(raw string) (title, problem string) {
	title = strings.TrimSpace(raw)
	if n := utf8.RuneCountInString(title); n < minTitleLength || n > maxTitleLength {
		return "", "must be between 1 and 200 characters"
	}
	return title, ""
}

func cleanDescription(raw string) (desc, problem string) {
	desc = strings.TrimSpace(raw)
	if utf8.RuneCountInString(desc) > maxDescLength {
		return "", "must be at most 4000 characters"
	}
	return desc, ""
}

func cleanName(raw string) (name, problem string) {
	name = strings.TrimSpace(raw)
	if n := utf8.RuneCountInString(name); n < minNameLength || n > maxNameLength {
		return "", "must be between 1 and 80 characters"
	}
	return name, ""
}

func storable(t time.Time) time.Time {
	if t.IsZero() {
		return time.Time{}
	}
	return t.UTC().Truncate(time.Microsecond)
}
