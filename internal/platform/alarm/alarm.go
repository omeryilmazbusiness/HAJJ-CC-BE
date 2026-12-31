// Package alarm tells the operators that something is going wrong: in the log,
// and by mail when there is an account to send with.
package alarm

import (
	"context"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

// Pause is how long an alarm of one name stays quiet after it was raised, so
// that an attack of a day is a few mails and not thousands.
const Pause = time.Hour

// Mail delivers one mail to the operators. A key is delivered once.
type Mail func(ctx context.Context, key, subject, text string) error

// Bell raises alarms. It is safe for concurrent use.
type Bell struct {
	log  *slog.Logger
	mail Mail
	// site tells the environments apart, whose mails arrive in the same inbox.
	site string
	now  func() time.Time

	mu   sync.Mutex
	last map[string]time.Time
}

// New returns a bell. Without mail it only writes to the log.
func New(log *slog.Logger, mail Mail, site string, now func() time.Time) *Bell {
	return &Bell{log: log, mail: mail, site: site, now: now, last: map[string]time.Time{}}
}

// Raise reports whether the alarm went out; it stays quiet within Pause of the last one.
func (b *Bell) Raise(ctx context.Context, name, subject, text string) bool {
	now := b.now()
	b.mu.Lock()
	if at, ok := b.last[name]; ok && now.Sub(at) < Pause {
		b.mu.Unlock()
		return false
	}
	b.last[name] = now
	b.mu.Unlock()

	b.log.Error("alarm", slog.String("alarm", name), slog.String("subject", subject), slog.String("text", text))
	if b.mail == nil {
		return true
	}
	subject = "HAJJ 360 alarm: " + subject
	if b.site != "" {
		text += "\n\n" + b.site
	}
	if err := b.mail(ctx, name+"@"+now.UTC().Format(time.RFC3339), subject, text+"\n"); err != nil {
		b.log.Error("alarm mail failed", slog.String("alarm", name), slog.String("error", err.Error()))
		// Try again soon, but not at once.
		b.mu.Lock()
		b.last[name] = now.Add(-Pause + 5*time.Minute)
		b.mu.Unlock()
		return false
	}
	return true
}

// Refusals counts the requests that the handlers behind it turned away.
type Refusals struct{ n atomic.Int64 }

// Take returns the count and starts again.
func (c *Refusals) Take() int64 { return c.n.Swap(0) }

// Count is the middleware.
func (c *Refusals) Count(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(&refusalWriter{ResponseWriter: w, count: c}, r)
	})
}

type refusalWriter struct {
	http.ResponseWriter
	count *Refusals
	done  bool
}

func (w *refusalWriter) WriteHeader(status int) {
	if !w.done && (status == http.StatusTooManyRequests || status == http.StatusBadRequest || status == http.StatusUnauthorized) {
		w.count.n.Add(1)
	}
	w.done = true
	w.ResponseWriter.WriteHeader(status)
}

// Unwrap lets http.ResponseController reach the connection.
func (w *refusalWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// Watch raises an alarm in each minute with more than most refusals, until ctx ends.
func (c *Refusals) Watch(ctx context.Context, bell *Bell, most int64, every time.Duration, words func(n int64) (subject, text string)) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if n := c.Take(); n > most {
				subject, text := words(n)
				bell.Raise(ctx, "refused", subject, text)
			}
		}
	}
}
