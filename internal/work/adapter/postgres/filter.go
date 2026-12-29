package postgres

import (
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

type filter struct {
	conditions []string
	args       []any
}

func (f *filter) after(column string, cursor uuid.UUID) {
	f.args = append(f.args, cursor)
	f.conditions = append(f.conditions, column+" > $"+strconv.Itoa(len(f.args)))
}

func (f *filter) equal(column string, id uuid.UUID) {
	if id == uuid.Nil {
		return
	}
	f.args = append(f.args, id)
	f.conditions = append(f.conditions, column+" = $"+strconv.Itoa(len(f.args)))
}

func (f *filter) text(column, value string) {
	if value == "" {
		return
	}
	f.args = append(f.args, value)
	f.conditions = append(f.conditions, column+" = $"+strconv.Itoa(len(f.args)))
}

func (f *filter) since(column string, at time.Time) {
	if at.IsZero() {
		return
	}
	f.args = append(f.args, at)
	f.conditions = append(f.conditions, column+" >= $"+strconv.Itoa(len(f.args)))
}

func (f *filter) query(selectFrom string, limit int) (string, []any) {
	f.args = append(f.args, limit)
	return selectFrom + " WHERE " + strings.Join(f.conditions, " AND ") +
		" ORDER BY id LIMIT $" + strconv.Itoa(len(f.args)), f.args
}

func nullUUID(id uuid.UUID) any {
	if id == uuid.Nil {
		return nil
	}
	return id
}

func nullTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}
