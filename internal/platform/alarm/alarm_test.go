package alarm_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/alarm"
)

func TestOneMailAnHourForEachAlarm(t *testing.T) {
	now, sent, fail := time.Now(), 0, error(nil)
	bell := alarm.New(slog.New(slog.NewTextHandler(io.Discard, nil)), func(context.Context, string, string, string) error { sent++; return fail }, "test", func() time.Time { return now })
	for _, step := range []struct {
		name  string
		after time.Duration
		fail  error
		want  int
	}{
		{"reports", 0, nil, 1}, {"reports", time.Minute, nil, 1}, {"storage", 0, nil, 2}, {"reports", time.Hour, nil, 3},
		{"queue", 0, errors.New("down"), 4}, {"queue", time.Minute, nil, 4}, {"queue", 5 * time.Minute, nil, 5},
	} {
		now, fail = now.Add(step.after), step.fail
		bell.Raise(context.Background(), step.name, "x", "y")
		if sent != step.want {
			t.Fatalf("%+v: %d mails", step, sent)
		}
	}
}

func TestRefusals(t *testing.T) {
	var c alarm.Refusals
	for _, status := range []int{200, 400, 401, 404, 429, 500} {
		h := c.Count(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }))
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/", nil))
	}
	if n := c.Take(); n != 3 || c.Take() != 0 {
		t.Fatalf("counted %d", n)
	}
}
