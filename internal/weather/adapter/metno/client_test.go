package metno_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/weather/adapter/metno"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/weather/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/weather/domain"
)

var start = time.Date(2027, 5, 15, 12, 0, 0, 0, time.UTC)

// world is the weather service and the clock.
type world struct {
	mu       sync.Mutex
	now      time.Time
	status   int
	unit     string
	requests []*http.Request
}

func (w *world) clock() time.Time { w.mu.Lock(); defer w.mu.Unlock(); return w.now }
func (w *world) set(after time.Duration, status int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.now, w.status = start.Add(after), status
}
func (w *world) asked() int { w.mu.Lock(); defer w.mu.Unlock(); return len(w.requests) }

func (w *world) ServeHTTP(rw http.ResponseWriter, r *http.Request) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.requests = append(w.requests, r)
	rw.Header().Set("Expires", w.now.Add(30*time.Minute).Format(http.TimeFormat))
	rw.Header().Set("Last-Modified", start.Format(http.TimeFormat))
	rw.WriteHeader(w.status)
	if w.status != http.StatusOK {
		return
	}
	first := 40.0
	if r.URL.Query().Get("lat") == "21.4140" {
		first = 38
	}
	fmt.Fprintf(rw, `{"type":"Feature","properties":{"meta":{"updated_at":"2027-05-15T11:20:00Z","units":{"air_temperature":%q}},"timeseries":[`, w.unit)
	for i := range 24 {
		if i > 0 {
			io.WriteString(rw, ",")
		}
		fmt.Fprintf(rw, `{"time":%q,"data":{"instant":{"details":{"air_temperature":%.1f}}}}`, start.Add(time.Duration(i)*time.Hour).Format(time.RFC3339), first+float64(i))
	}
	io.WriteString(rw, `]}}`)
}

func setUp(t *testing.T) (*world, *app.Service) {
	w := &world{now: start, status: http.StatusOK, unit: "celsius"}
	srv := httptest.NewServer(w)
	t.Cleanup(srv.Close)
	return w, app.NewService(metno.New(srv.URL, "https://example.com"), slog.New(slog.DiscardHandler), w.clock)
}

func want(t *testing.T, s *app.Service, arafat, mina float64) {
	t.Helper()
	got, err := s.Now(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Place != "ARAFAT" || got[1].Place != "MINA" || got[0].Celsius != arafat || got[1].Celsius != mina {
		t.Fatalf("%+v, want %v and %v", got, arafat, mina)
	}
}

func TestAsksOnceForEverybody(t *testing.T) {
	w, s := setUp(t)
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() { _, _ = s.Now(context.Background()) })
	}
	wg.Wait()
	want(t, s, 40, 38)
	if n := w.asked(); n != 2 {
		t.Fatalf("%d requests for two places", n)
	}
	r := w.requests[0]
	if r.UserAgent() != "hajj-cc-be/1.0 https://example.com" || r.URL.Query().Get("altitude") == "" {
		t.Errorf("asked as %q for %s", r.UserAgent(), r.URL)
	}
	// Between the hours, still from the same answer.
	w.set(15*time.Minute, http.StatusOK)
	want(t, s, 40.3, 38.3)
	if n := w.asked(); n != 2 {
		t.Fatalf("%d requests before the answer had run out", n)
	}
	// Then only whether there is something new.
	w.set(31*time.Minute, http.StatusNotModified)
	want(t, s, 40.5, 38.5)
	if n := w.asked(); n != 4 || w.requests[3].Header.Get("If-Modified-Since") != start.Format(http.TimeFormat) {
		t.Fatalf("%d requests, the last with %v", n, w.requests[n-1].Header)
	}
}

func TestSilenceOfTheService(t *testing.T) {
	w, s := setUp(t)
	want(t, s, 40, 38)
	w.set(time.Hour, http.StatusTooManyRequests)
	want(t, s, 41, 39)
	want(t, s, 41, 39)
	if n := w.asked(); n != 4 {
		t.Fatalf("%d requests: a refusal is not repeated at once", n)
	}
	w.set(6*time.Hour+time.Minute, http.StatusBadGateway)
	if _, err := s.Now(context.Background()); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("an old number is still shown: %v", err)
	}
	w.set(6*time.Hour+10*time.Minute, http.StatusOK)
	want(t, s, 46.2, 44.2)
}

func TestUnknownUnitIsRefused(t *testing.T) {
	w, s := setUp(t)
	w.unit = "fahrenheit"
	if _, err := s.Now(context.Background()); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("got %v", err)
	}
}

func TestWithoutASource(t *testing.T) {
	if _, err := app.NewService(nil, slog.New(slog.DiscardHandler), time.Now).Now(context.Background()); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("got %v", err)
	}
}
