package httpx_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/httpx"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
)

func queryOf(values url.Values) *httpx.Query {
	return httpx.ParseQuery(httptest.NewRequest(http.MethodGet, "/things?"+values.Encode(), nil))
}

func TestQueryReadsWhatIsThere(t *testing.T) {
	campID, cursor := uuid.New(), uuid.New()
	q := queryOf(url.Values{
		"camp_id": {campID.String()}, "after": {cursor.String()}, "limit": {"25"},
		"type": {"public"}, "q": {"  kitchen  "},
	})
	if got := q.UUID("camp_id"); got != campID {
		t.Errorf("camp_id = %s", got)
	}
	if got := q.Cursor(); got != cursor {
		t.Errorf("after = %s", got)
	}
	if got := q.Limit(200); got != 25 {
		t.Errorf("limit = %d", got)
	}
	if got := q.OneOf("type", "hajj", "public"); got != "public" {
		t.Errorf("type = %q", got)
	}
	if got := q.Text("q", 100); got != "kitchen" {
		t.Errorf("q = %q", got)
	}
	if err := q.Err(); err != nil {
		t.Errorf("a valid query was refused: %v", err)
	}
}

// Absent means "any" or "the default"; it is never an error.
func TestQueryAbsentParameters(t *testing.T) {
	q := queryOf(nil)
	if q.UUID("camp_id") != uuid.Nil || q.Cursor() != uuid.Nil || q.Limit(200) != 0 || q.OneOf("type", "hajj") != "" || q.Text("q", 10) != "" {
		t.Error("an absent parameter did not read as its zero value")
	}
	if err := q.Err(); err != nil {
		t.Errorf("an empty query was refused: %v", err)
	}
	// Present but empty is absent: "?camp_id=" is what a form sends.
	q = queryOf(url.Values{"camp_id": {""}, "limit": {""}, "type": {""}})
	q.UUID("camp_id")
	q.Limit(200)
	q.OneOf("type", "hajj")
	if err := q.Err(); err != nil {
		t.Errorf("empty parameters were refused: %v", err)
	}
}

// A filter that is ignored returns more than was asked for. So every bad
// parameter is refused, and all of them are named at once.
func TestQueryReportsEveryBadParameter(t *testing.T) {
	q := queryOf(url.Values{
		"camp_id": {"12"}, "after": {"page-2"}, "limit": {"0"}, "type": {"storage"}, "q": {strings.Repeat("x", 101)},
	})
	q.UUID("camp_id")
	q.Cursor()
	q.Limit(200)
	q.OneOf("type", "hajj", "public")
	q.Text("q", 100)

	err := q.Err()
	if !errors.Is(err, httpx.ErrInvalidQuery) || apperr.KindOf(err) != apperr.KindInvalid {
		t.Fatalf("got %v, want ErrInvalidQuery", err)
	}
	e, _ := apperr.As(err)
	for _, name := range []string{"camp_id", "after", "limit", "type", "q"} {
		if e.Fields[name] == "" {
			t.Errorf("%s is not reported: %v", name, e.Fields)
		}
	}
	if len(e.Fields) != 5 {
		t.Errorf("fields = %v", e.Fields)
	}
	if !strings.Contains(e.Fields["type"], "hajj, public") || !strings.Contains(e.Fields["limit"], "200") {
		t.Errorf("the messages must say what is allowed: %v", e.Fields)
	}
}

func TestQueryLimitBounds(t *testing.T) {
	for raw, ok := range map[string]bool{"1": true, "200": true, "201": false, "0": false, "-5": false, "ten": false, "1.5": false, "1e2": false} {
		q := queryOf(url.Values{"limit": {raw}})
		q.Limit(200)
		if got := q.Err() == nil; got != ok {
			t.Errorf("limit=%s accepted = %t, want %t", raw, got, ok)
		}
	}
}

// Unread parameters are not this type's business: a route reads the ones it
// knows.
func TestQueryIgnoresWhatIsNotRead(t *testing.T) {
	q := queryOf(url.Values{"utm_source": {"mail"}, "camp_id": {"not-an-id"}})
	if err := q.Err(); err != nil {
		t.Errorf("a parameter nobody read was refused: %v", err)
	}
}

func TestDecodeLargeJSON(t *testing.T) {
	body := `{"name":"` + strings.Repeat("x", 2<<20) + `"}`
	var dst struct {
		Name string `json:"name"`
	}

	// The ordinary decoder refuses it...
	rec := httptest.NewRecorder()
	err := httpx.DecodeJSON(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)), &dst)
	var tooLarge *http.MaxBytesError
	if !errors.As(err, &tooLarge) {
		t.Fatalf("got %v, want the body refused as too large", err)
	}
	// ...a route that named a larger cap takes it...
	rec = httptest.NewRecorder()
	if err := httpx.DecodeLargeJSON(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)), &dst, 4<<20); err != nil {
		t.Fatalf("a body under the route's cap: %v", err)
	}
	if len(dst.Name) != 2<<20 {
		t.Errorf("decoded %d bytes", len(dst.Name))
	}
	// ...and that cap is a cap.
	rec = httptest.NewRecorder()
	err = httpx.DecodeLargeJSON(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)), &dst, 1<<21)
	if !errors.As(err, &tooLarge) {
		t.Errorf("got %v, want the body refused as too large", err)
	}
	// Everything else is as strict as for small bodies.
	rec = httptest.NewRecorder()
	err = httpx.DecodeLargeJSON(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"name":"x","extra":1}`)), &dst, 4<<20)
	if e, ok := apperr.As(err); !ok || e.Fields["extra"] == "" {
		t.Errorf("an unknown field: %v", err)
	}
}
