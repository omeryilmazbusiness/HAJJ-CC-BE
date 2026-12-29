package httpx

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
)

// ErrInvalidQuery reports query parameters that cannot be understood. A
// filter that is silently ignored returns more than the client asked for,
// so a bad parameter is refused, never skipped.
var ErrInvalidQuery = apperr.Invalid("invalid_query", "Query parameters are invalid.")

// Query reads the query parameters of a request and collects every problem,
// so that a client learns all of them at once:
//
//	q := httpx.ParseQuery(r)
//	campID, limit := q.UUID("camp_id"), q.Limit(200)
//	if err := q.Err(); err != nil { return err }
type Query struct {
	values url.Values
	fields map[string]string
}

func ParseQuery(r *http.Request) *Query {
	return &Query{values: r.URL.Query(), fields: map[string]string{}}
}

// UUID returns the parameter as an id, or uuid.Nil when it is absent.
func (q *Query) UUID(name string) uuid.UUID {
	raw := q.values.Get(name)
	if raw == "" {
		return uuid.Nil
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		q.fields[name] = "must be an id"
	}
	return id
}

// Cursor returns the "after" parameter of a paginated list.
func (q *Query) Cursor() uuid.UUID {
	raw := q.values.Get("after")
	if raw == "" {
		return uuid.Nil
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		q.fields["after"] = "must be the next_cursor of a previous page"
	}
	return id
}

// Limit returns the "limit" parameter, or zero when it is absent, which
// lets the use case apply its default.
func (q *Query) Limit(maximum int) int {
	raw := q.values.Get("limit")
	if raw == "" {
		return 0
	}
	limit, err := strconv.Atoi(raw)
	if err != nil || limit < 1 || limit > maximum {
		q.fields["limit"] = "must be an integer between 1 and " + strconv.Itoa(maximum)
	}
	return limit
}

// OneOf returns the parameter if it is one of the allowed values, or ""
// when it is absent.
func (q *Query) OneOf(name string, allowed ...string) string {
	raw := q.values.Get(name)
	if raw != "" && !slices.Contains(allowed, raw) {
		q.fields[name] = "must be one of " + strings.Join(allowed, ", ")
	}
	return raw
}

// Text returns the parameter trimmed, refusing more than maxLength bytes.
func (q *Query) Text(name string, maxLength int) string {
	raw := strings.TrimSpace(q.values.Get(name))
	if len(raw) > maxLength {
		q.fields[name] = "must be at most " + strconv.Itoa(maxLength) + " characters"
	}
	return raw
}

// Err returns ErrInvalidQuery naming every bad parameter, or nil.
// Time returns an RFC 3339 time, or the zero time when the parameter is missing.
func (q *Query) Time(name string) time.Time {
	raw := q.values.Get(name)
	if raw == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		q.fields[name] = "must be a time such as 2027-01-31T08:00:00Z"
	}
	return t
}

func (q *Query) Err() error {
	if len(q.fields) > 0 {
		return ErrInvalidQuery.WithFields(q.fields)
	}
	return nil
}
