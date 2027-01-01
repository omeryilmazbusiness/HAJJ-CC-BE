package domain

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

// What can happen to a task, as its log tells it.
const (
	LogCreated   = "created"
	LogAssigned  = "assigned"
	LogChanged   = "changed"
	LogStarted   = "started"
	LogBlocked   = "blocked"
	LogSubmitted = "submitted"
	LogVerified  = "verified"
	LogReturned  = "returned"
	LogCompleted = "completed"
	LogCancelled = "cancelled"
	LogCommented = "commented"
)

const maxNoteLength = 1000

// LogEntry is one step in the life of a task, or a comment on it.
type LogEntry struct {
	ID       uuid.UUID
	TenantID uuid.UUID
	TaskID   uuid.UUID
	UnitID   uuid.UUID // the place it was about; Nil for the whole task
	Action   string
	ActorID  uuid.UUID
	PersonID uuid.UUID // whom the task was given to
	Note     string
	At       time.Time

	// Read only.
	ActorName  string
	PersonName string
}

// CleanNote checks what somebody wrote: a comment, or why work cannot go on.
func CleanNote(raw string) (string, error) {
	note := strings.TrimSpace(raw)
	if n := utf8.RuneCountInString(note); n < 1 || n > maxNoteLength {
		return "", ErrNoteInvalid.WithFields(map[string]string{"note": "must be between 1 and 1000 characters"})
	}
	return note, nil
}
