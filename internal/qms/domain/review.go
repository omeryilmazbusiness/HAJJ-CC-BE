package domain

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
)

// Steps of an issue after its report, as the log names them.
const (
	ActionAcknowledged = "acknowledged"
	ActionStarted      = "started"
	ActionSubmitted    = "submitted"
	ActionReturned     = "returned"
	ActionApproved     = "approved"
	ActionBlocked      = "blocked"
	ActionRejected     = "rejected"
	// ActionAccepted lets a suspicious report through.
	ActionAccepted = "accepted"

	maxNote = 1000
)

var (
	ErrReviewInvalid = apperr.Invalid("qms_review_invalid", "The step cannot be recorded like this.")
	ErrNotYours      = apperr.Forbidden("qms_step_not_allowed", "This step belongs to somebody more senior.")
)

// Chain is who a blocked issue goes to, the nearest first. The camp manager
// starts it, and it ends with the GPM.
var Chain = []struct {
	Level int
	Kind  string
}{
	{LevelRegionSupervisor, RecipientSupervisor},
	{LevelSectorGM, RecipientSectorGM},
	{LevelGPM, RecipientGPM},
}

// LogEntry is one step of an issue. It is never changed.
type LogEntry struct {
	ID      uuid.UUID
	Action  string
	ActorID uuid.UUID
	// ActorName is filled in when an issue is read.
	ActorName string
	// ActorLevel is how senior the actor was at the place of the issue.
	ActorLevel int
	// Round is the number of the submission that this step sends or decides on, else 0.
	Round     int
	Note      string
	CreatedAt time.Time
}

// Actor is who takes a step.
type Actor struct {
	UserID uuid.UUID
	// Level at the place of the issue; whoever manages the whole company counts as the GPM.
	Level int
}

func (a Actor) isGPM() bool { return a.Level <= LevelGPM }

// Rounds is how often the work has been sent in for review.
func (i *Issue) Rounds() int {
	n := 0
	for _, e := range i.Log {
		if e.Action == ActionSubmitted {
			n++
		}
	}
	return n
}

// Record adds a step to the log.
func (i *Issue) Record(id uuid.UUID, action string, by Actor, round int, note string, now time.Time) {
	i.Log = append(i.Log, LogEntry{
		ID: id, Action: action, ActorID: by.UserID, ActorLevel: by.Level, Round: round, Note: note, CreatedAt: now.UTC(),
	})
}

func checkNote(note string, required bool) (string, error) {
	note = strings.TrimSpace(note)
	n := utf8.RuneCountInString(note)
	if n > maxNote || (required && n == 0) {
		return "", ErrReviewInvalid.WithFields(map[string]string{"note": fmt.Sprintf("must be between 1 and %d characters", maxNote)})
	}
	return note, nil
}

// Submit sends the finished work in for review. It needs a photo of how it
// looks now; a blocked issue can be solved too, by whoever has a way.
func (i *Issue) Submit(id uuid.UUID, by Actor, note string, media []Attachment, now time.Time) error {
	switch i.Status {
	case StatusOpen, StatusAcknowledged, StatusInProgress, StatusBlocked:
	default:
		return ErrTransition
	}
	note, err := checkNote(note, false)
	if err != nil {
		return err
	}
	videos := 0
	for _, a := range media {
		if a.IsVideo() {
			videos++
		}
	}
	if len(media) == videos {
		return ErrPhotoRequired
	}
	if videos > MaxPublicVideos || len(media)-videos > MaxPublicPhotos {
		return ErrTooManyPhotos.WithFields(map[string]string{
			"photos": fmt.Sprintf("at most %d photos and %d video", MaxPublicPhotos, MaxPublicVideos),
		})
	}
	t, round := now.UTC(), i.Rounds()+1
	for _, a := range media {
		a.TenantID, a.IssueID, a.UploadedBy, a.CreatedAt, a.Round = i.TenantID, i.ID, by.UserID, t, round
		i.Attachments = append(i.Attachments, a)
	}
	if i.AcknowledgedAt == nil {
		i.AcknowledgedAt = &t
	}
	i.Status, i.HeldBy, i.ResolvedAt, i.UpdatedAt = StatusResolved, 0, &t, t
	i.Record(id, ActionSubmitted, by, round, note, now)
	return nil
}

// Approve completes work that was sent in. Only the GPM can.
func (i *Issue) Approve(id uuid.UUID, by Actor, note string, now time.Time) error {
	if i.Status != StatusResolved {
		return ErrTransition
	}
	if !by.isGPM() {
		return ErrNotYours
	}
	note, err := checkNote(note, false)
	if err != nil {
		return err
	}
	t := now.UTC()
	i.Status, i.ClosedAt, i.UpdatedAt = StatusClosed, &t, t
	i.Record(id, ActionApproved, by, i.Rounds(), note, now)
	return nil
}

// Return gives the issue back to the camp manager with an explanation: the GPM
// what is wrong with the work, or whoever a blocked issue waits for how to solve it.
func (i *Issue) Return(id uuid.UUID, by Actor, note string, now time.Time) error {
	round := 0
	switch i.Status {
	case StatusResolved:
		if !by.isGPM() {
			return ErrNotYours
		}
		round = i.Rounds()
	case StatusBlocked:
		if by.Level > i.HeldBy {
			return ErrNotYours
		}
	default:
		return ErrTransition
	}
	note, err := checkNote(note, true)
	if err != nil {
		return err
	}
	i.Status, i.HeldBy, i.ResolvedAt, i.UpdatedAt = StatusInProgress, 0, nil, now.UTC()
	i.Record(id, ActionReturned, by, round, note, now)
	return nil
}

// CheckBlock reports whether by may say that they cannot solve the issue.
func (i *Issue) CheckBlock(by Actor) error {
	switch i.Status {
	case StatusOpen, StatusAcknowledged, StatusInProgress:
	case StatusBlocked:
		if by.Level > i.HeldBy {
			return ErrNotYours
		}
	default:
		return ErrTransition
	}
	if by.isGPM() {
		// There is nobody above the GPM.
		return ErrTransition
	}
	return nil
}

// Block passes the issue on to the role at level next, with the reason why it
// cannot be solved below. Those who hold that role get to see it.
func (i *Issue) Block(id uuid.UUID, by Actor, note string, next int, recipients []Recipient, now time.Time) error {
	if err := i.CheckBlock(by); err != nil {
		return err
	}
	note, err := checkNote(note, true)
	if err != nil {
		return err
	}
	for _, r := range recipients {
		if !i.isRecipient(r.UserID) {
			i.Recipients = append(i.Recipients, r)
		}
	}
	t := now.UTC()
	if i.AcknowledgedAt == nil {
		i.AcknowledgedAt = &t
	}
	i.Status, i.HeldBy, i.UpdatedAt = StatusBlocked, next, t
	i.Record(id, ActionBlocked, by, 0, note, now)
	return nil
}

func (i *Issue) isRecipient(userID uuid.UUID) bool {
	for _, r := range i.Recipients {
		if r.UserID == userID {
			return true
		}
	}
	return false
}
