package domain

import (
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

var errBatchIDs = errors.New("work: batch id and tenant id are required")

// WorkBatch groups tasks created together (Excel import, Imtithal checklist spawn).
type WorkBatch struct {
	ID        uuid.UUID
	TenantID  uuid.UUID
	Program   string
	Name      string
	SeasonID  uuid.UUID
	Source    string
	ItemCount int
	CreatedBy uuid.UUID
	CreatedAt time.Time
	UpdatedAt time.Time
}

// NewWorkBatch builds a batch header before its tasks are inserted.
func NewWorkBatch(id, tenantID, createdBy uuid.UUID, program, name, source string, seasonID uuid.UUID, itemCount int, now time.Time) (*WorkBatch, error) {
	if id == uuid.Nil || tenantID == uuid.Nil || createdBy == uuid.Nil {
		return nil, errBatchIDs
	}
	fields := map[string]string{}
	if !ValidProgram(program) {
		fields["program"] = "must be cahiziye, imtithal or quality_quantity"
	}
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n < 1 || n > 120 {
		fields["name"] = "must be between 1 and 120 characters"
	}
	switch source {
	case BatchSourceExcel, BatchSourceChecklist, BatchSourceManual:
	default:
		fields["source"] = "must be excel, checklist or manual"
	}
	if itemCount < 0 {
		fields["item_count"] = "must be zero or more"
	}
	if len(fields) > 0 {
		return nil, ErrBatchInvalid.WithFields(fields)
	}
	now = storable(now)
	return &WorkBatch{
		ID: id, TenantID: tenantID, Program: program, Name: name, SeasonID: seasonID,
		Source: source, ItemCount: itemCount, CreatedBy: createdBy,
		CreatedAt: now, UpdatedAt: now,
	}, nil
}
