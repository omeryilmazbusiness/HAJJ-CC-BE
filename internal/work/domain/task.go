package domain

import (
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

// Task status values.
const (
	StatusOpen        = "open"
	StatusInProgress  = "in_progress"
	StatusReadyToTest = "ready_to_test"
	// StatusBlocked is for a place only; the task counts such places.
	StatusBlocked   = "blocked"
	StatusDone      = "done"
	StatusCancelled = "cancelled"
)

// Task priority values.
const (
	PriorityLow    = "low"
	PriorityNormal = "normal"
	PriorityHigh   = "high"
	PriorityUrgent = "urgent"
)

var errTaskIDs = errors.New("work: task id and tenant id are required")

// TaskAttributes are the editable properties supplied when creating or
// updating a task.
type TaskAttributes struct {
	Title       string
	Description string
	Priority    string
	Program     string
	// ExternalCode is the Excel/checklist line code (optional).
	ExternalCode string
	BatchID      uuid.UUID
	// ScopeID is the node the task belongs to; uuid.Nil means the company.
	ScopeID      uuid.UUID
	ScopeKind    scope.Kind
	SLAProfileID uuid.UUID
	AssigneeID   uuid.UUID
}

// Task is a unit of work hanging on a place in the organization tree.
type Task struct {
	ID uuid.UUID
	// Number is counted per company and given when the task is stored.
	Number           int64
	TenantID         uuid.UUID
	Title            string
	Description      string
	Status           string
	Priority         string
	Program          string
	ExternalCode     string
	BatchID          uuid.UUID
	Path             scope.Path
	AssigneeID       uuid.UUID
	CreatedBy        uuid.UUID
	SLAProfileID     uuid.UUID
	DueAt            time.Time
	WarnAt           time.Time
	BreachAt         time.Time
	WarnSent         bool
	BreachedHandled  bool
	LastEscalationAt time.Time
	StartedAt        time.Time
	CompletedAt      time.Time
	UnitsTotal       int
	UnitsDone        int
	UnitsBlocked     int
	UnitsReady       int
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// ProgressPercent is how much of the impact area is STE-verified (0–100).
func (t *Task) ProgressPercent() int {
	return UnitProgress{Total: t.UnitsTotal, Done: t.UnitsDone}.ProgressPercent()
}

// SyncFromUnits refreshes counters and rolls the parent status up from units.
func (t *Task) SyncFromUnits(progress UnitProgress, now time.Time) {
	now = storable(now)
	t.UnitsTotal = progress.Total
	t.UnitsDone = progress.Done
	t.UnitsBlocked = progress.Blocked
	t.UnitsReady = progress.Ready
	active := progress.Total - progress.Cancelled
	switch {
	case t.Status == StatusCancelled:
		// leave cancelled
	case active > 0 && progress.Done >= active:
		t.Status = StatusDone
		if t.CompletedAt.IsZero() {
			t.CompletedAt = now
		}
	case active > 0 && progress.Done+progress.Ready >= active:
		t.Status = StatusReadyToTest
		t.CompletedAt = time.Time{}
	case progress.InProgress > 0 || progress.Ready > 0 || progress.Done > 0 || progress.Blocked > 0:
		t.Status = StatusInProgress
		if t.StartedAt.IsZero() {
			t.StartedAt = now
		}
		t.CompletedAt = time.Time{}
	default:
		t.Status = StatusOpen
		t.CompletedAt = time.Time{}
	}
	t.UpdatedAt = now
}

// NewTask builds a task at path for the creator. Deadlines come from profile
// when one is supplied.
func NewTask(id, tenantID, createdBy uuid.UUID, path scope.Path, attrs TaskAttributes, profile *SLAProfile, now time.Time) (*Task, error) {
	if id == uuid.Nil || tenantID == uuid.Nil || createdBy == uuid.Nil {
		return nil, errTaskIDs
	}
	if err := validatePath(path); err != nil {
		return nil, err
	}
	t := &Task{
		ID: id, TenantID: tenantID, CreatedBy: createdBy, Path: path,
		Status: StatusOpen, CreatedAt: storable(now), UpdatedAt: storable(now),
	}
	if err := t.applyAttrs(attrs, profile, now, true); err != nil {
		return nil, err
	}
	return t, nil
}

func (t *Task) applyAttrs(attrs TaskAttributes, profile *SLAProfile, now time.Time, creating bool) error {
	fields := map[string]string{}
	title, problem := cleanTitle(attrs.Title)
	if problem != "" {
		fields["title"] = problem
	}
	desc, problem := cleanDescription(attrs.Description)
	if problem != "" {
		fields["description"] = problem
	}
	priority := attrs.Priority
	if priority == "" && creating {
		priority = PriorityNormal
	}
	if !validPriority(priority) {
		fields["priority"] = "must be low, normal, high or urgent"
	}
	program := attrs.Program
	if program == "" {
		program = t.Program
	}
	if creating && program == "" {
		fields["program"] = "must be cahiziye, imtithal, quality_quantity, custom or announcement"
	} else if program != "" && !ValidProgram(program) {
		fields["program"] = "must be cahiziye, imtithal, quality_quantity, custom or announcement"
	}
	code := strings.TrimSpace(attrs.ExternalCode)
	if utf8.RuneCountInString(code) > 80 {
		fields["external_code"] = "must be at most 80 characters"
	}
	if attrs.SLAProfileID != uuid.Nil && profile == nil {
		fields["sla_profile_id"] = "is unknown"
	}
	if profile != nil && attrs.SLAProfileID != uuid.Nil && profile.ID != attrs.SLAProfileID {
		fields["sla_profile_id"] = "does not match the loaded profile"
	}
	if len(fields) > 0 {
		return ErrTaskInvalid.WithFields(fields)
	}
	t.Title, t.Description, t.Priority = title, desc, priority
	if creating || attrs.Program != "" {
		t.Program = program
	}
	t.ExternalCode = code
	if attrs.BatchID != uuid.Nil {
		t.BatchID = attrs.BatchID
	}
	t.AssigneeID = attrs.AssigneeID
	if profile != nil {
		t.SLAProfileID = profile.ID
		warnAt, breachAt := profile.DeadlinesFrom(now)
		t.WarnAt, t.BreachAt, t.DueAt = warnAt, breachAt, breachAt
	} else {
		t.SLAProfileID = uuid.Nil
		t.WarnAt, t.BreachAt, t.DueAt = time.Time{}, time.Time{}, time.Time{}
	}
	t.UpdatedAt = storable(now)
	return nil
}

// Update replaces title, description, priority, program, time limit and
// assignee while the task is not closed. The place stays: its units hang on it.
// A time limit runs from the creation of the task, so changing a word does not
// give more time, and a longer limit takes back a warning that came too early.
func (t *Task) Update(attrs TaskAttributes, profile *SLAProfile, now time.Time) error {
	if t.closed() {
		return ErrTaskClosed
	}
	if attrs.Program != "" && PolicyFor(attrs.Program).IsAnnouncement() != PolicyFor(t.Program).IsAnnouncement() {
		// The units of an announcement are people, those of field work are places.
		return ErrTaskInvalid.WithFields(map[string]string{"program": "an announcement and field work cannot be turned into each other"})
	}
	before := *t
	if err := t.applyAttrs(attrs, profile, now, false); err != nil {
		return err
	}
	if t.SLAProfileID == before.SLAProfileID {
		t.WarnAt, t.BreachAt, t.DueAt = before.WarnAt, before.BreachAt, before.DueAt
		return nil
	}
	if profile != nil {
		t.WarnAt, t.BreachAt = profile.DeadlinesFrom(t.CreatedAt)
		t.DueAt = t.BreachAt
	}
	t.WarnSent = t.WarnSent && !t.WarnAt.IsZero() && !t.WarnAt.After(now)
	if t.BreachAt.IsZero() || t.BreachAt.After(now) {
		t.BreachedHandled, t.LastEscalationAt = false, time.Time{}
	}
	return nil
}

// Assign sets or clears the assignee.
func (t *Task) Assign(assigneeID uuid.UUID, now time.Time) error {
	if t.closed() {
		return ErrTaskClosed
	}
	t.AssigneeID = assigneeID
	t.UpdatedAt = storable(now)
	return nil
}

// Start moves open → in_progress.
func (t *Task) Start(now time.Time) error {
	if t.Status != StatusOpen {
		return ErrTaskTransition
	}
	now = storable(now)
	t.Status = StatusInProgress
	t.StartedAt = now
	t.UpdatedAt = now
	return nil
}

// Complete is refused for every operational program: done is reached only via
// SubmitForTest (with photo evidence) then Verify by a Field Test Engineer.
func (t *Task) Complete(now time.Time) error {
	if PolicyFor(t.Program).RequiresVerification() {
		return ErrTaskTransition
	}
	if t.Status != StatusOpen && t.Status != StatusInProgress {
		return ErrTaskTransition
	}
	now = storable(now)
	t.Status = StatusDone
	t.CompletedAt = now
	t.UpdatedAt = now
	return nil
}

// SubmitForTest moves open/in_progress → ready_to_test after evidence is attached.
func (t *Task) SubmitForTest(evidenceCount int, now time.Time) error {
	if !PolicyFor(t.Program).AllowsReadyToTest() {
		return ErrTaskTransition
	}
	if t.Status != StatusOpen && t.Status != StatusInProgress {
		return ErrTaskTransition
	}
	if evidenceCount < 1 {
		return ErrEvidenceRequired
	}
	now = storable(now)
	if t.StartedAt.IsZero() {
		t.StartedAt = now
	}
	t.Status = StatusReadyToTest
	t.UpdatedAt = now
	return nil
}

// Verify moves ready_to_test → done (field test engineer approval).
func (t *Task) Verify(now time.Time) error {
	if t.Status != StatusReadyToTest {
		return ErrTaskTransition
	}
	now = storable(now)
	t.Status = StatusDone
	t.CompletedAt = now
	t.UpdatedAt = now
	return nil
}

// Cancel moves open/in_progress/ready_to_test → cancelled.
func (t *Task) Cancel(now time.Time) error {
	if t.Status != StatusOpen && t.Status != StatusInProgress && t.Status != StatusReadyToTest {
		return ErrTaskTransition
	}
	now = storable(now)
	t.Status = StatusCancelled
	t.CompletedAt = now
	t.UpdatedAt = now
	return nil
}

// MarkWarned records that the warn notification was emitted.
func (t *Task) MarkWarned(now time.Time) error {
	if t.closed() || t.WarnSent {
		return nil
	}
	t.WarnSent = true
	t.UpdatedAt = storable(now)
	return nil
}

// MarkBreached records that the breach was handled once.
func (t *Task) MarkBreached(now time.Time) error {
	if t.closed() {
		return nil
	}
	now = storable(now)
	t.BreachedHandled = true
	t.LastEscalationAt = now
	t.UpdatedAt = now
	return nil
}

// RecordEscalation bumps the last escalation timestamp.
func (t *Task) RecordEscalation(now time.Time) {
	now = storable(now)
	t.LastEscalationAt = now
	t.UpdatedAt = now
}

func (t *Task) closed() bool {
	return t.Status == StatusDone || t.Status == StatusCancelled
}

func validPriority(p string) bool {
	switch p {
	case PriorityLow, PriorityNormal, PriorityHigh, PriorityUrgent:
		return true
	}
	return false
}

func validatePath(path scope.Path) error {
	kind := path.Kind()
	switch kind {
	case scope.Company:
		return nil
	case scope.Sector:
		if path.SectorID == uuid.Nil {
			return ErrScopeInvalid
		}
	case scope.Region:
		if path.SectorID == uuid.Nil || path.RegionID == uuid.Nil {
			return ErrScopeInvalid
		}
	case scope.Camp:
		if path.SectorID == uuid.Nil || path.RegionID == uuid.Nil || path.CampID == uuid.Nil {
			return ErrScopeInvalid
		}
	case scope.Tent:
		if path.SectorID == uuid.Nil || path.RegionID == uuid.Nil || path.CampID == uuid.Nil || path.TentID == uuid.Nil {
			return ErrScopeInvalid
		}
	default:
		return ErrScopeInvalid
	}
	return nil
}
