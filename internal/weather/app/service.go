// Package app holds the use case of the weather module.
package app

import (
	"context"
	"log/slog"
	"math"
	"sync"
	"time"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/weather/domain"
)

// Forecast is what a source says about one place.
type Forecast struct {
	Series domain.Series
	// IssuedAt is when the source calculated it.
	IssuedAt time.Time
	// Expires is when it is worth asking again.
	Expires time.Time
	// Version lets the source answer "nothing new".
	Version string
}

// Source is a weather service. Given the version already held, it returns
// unchanged true, with only Expires set, when there is nothing newer.
type Source interface {
	Forecast(ctx context.Context, p domain.Place, version string) (f Forecast, unchanged bool, err error)
}

const (
	// askTimeout bounds how long a screen can wait for the source.
	askTimeout = 5 * time.Second
	// The source says when to ask again; these are the limits of that.
	minKeep = 5 * time.Minute
	maxKeep = 2 * time.Hour
	// retryAfter is the pause after a failure.
	retryAfter = 5 * time.Minute
	// maxSilence is how long the last forecast is still used while the source
	// does not answer. After that an old number is worse than none.
	maxSilence = 6 * time.Hour
)

// Reading is how warm it is at one place now.
type Reading struct {
	Place    string
	Celsius  float64
	At       time.Time
	IssuedAt time.Time
}

// Service answers from what it holds and asks the source only when that has
// run out, however many people look at the screens.
type Service struct {
	source Source
	log    *slog.Logger
	now    func() time.Time
	held   []*holder
}

type holder struct {
	place domain.Place

	mu       sync.Mutex
	forecast Forecast
	heardAt  time.Time
	askAt    time.Time
}

// NewService builds the use case. Without a source the temperature is never known.
func NewService(source Source, log *slog.Logger, now func() time.Time) *Service {
	s := &Service{source: source, log: log, now: now}
	for _, p := range domain.Places {
		s.held = append(s.held, &holder{place: p})
	}
	return s
}

// Now returns the places whose temperature is known. It fails when none is.
func (s *Service) Now(ctx context.Context) ([]Reading, error) {
	if s.source == nil {
		return nil, domain.ErrUnavailable
	}
	found := make([]*Reading, len(s.held))
	var wg sync.WaitGroup
	for i, h := range s.held {
		wg.Go(func() { found[i] = s.read(ctx, h) })
	}
	wg.Wait()
	var out []Reading
	for _, r := range found {
		if r != nil {
			out = append(out, *r)
		}
	}
	if len(out) == 0 {
		return nil, domain.ErrUnavailable
	}
	return out, nil
}

// read holds the lock while it asks, so that many screens cause one request.
func (s *Service) read(ctx context.Context, h *holder) *Reading {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !s.now().Before(h.askAt) {
		s.ask(ctx, h)
	}
	now := s.now().UTC()
	if now.Sub(h.heardAt) > maxSilence {
		return nil
	}
	c, ok := h.forecast.Series.At(now)
	if !ok {
		return nil
	}
	return &Reading{Place: h.place.Code, Celsius: math.Round(c*10) / 10, At: now.Truncate(time.Second), IssuedAt: h.forecast.IssuedAt}
}

func (s *Service) ask(ctx context.Context, h *holder) {
	// A person who closes the page must not cut off the answer for the others.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), askTimeout)
	defer cancel()
	next, unchanged, err := s.source.Forecast(ctx, h.place, h.forecast.Version)
	now := s.now()
	if err != nil {
		h.askAt = now.Add(retryAfter)
		s.log.Warn("the weather service did not answer", slog.String("place", h.place.Code), slog.String("error", err.Error()))
		return
	}
	h.heardAt = now
	h.askAt = now.Add(min(max(next.Expires.Sub(now), minKeep), maxKeep))
	if !unchanged {
		h.forecast = next
	}
}
