package httpx

import (
	"math"
	"net/http"
	"net/netip"
	"strconv"
	"sync"
	"time"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/reqinfo"
)

var errRateLimited = apperr.RateLimited("rate_limited", "Too many requests. Try again later.")

// RateLimiter is a token bucket per key: each key may burst up to its
// capacity and is refilled at a steady rate.
//
// Buckets live in this process, so with N API instances a client gets up to N
// times the configured rate. That is acceptable for abuse protection; a
// shared store is needed only if the limit must be exact.
type RateLimiter struct {
	perSecond float64
	burst     float64
	now       func() time.Time

	mu        sync.Mutex
	buckets   map[string]bucket
	lastSweep time.Time
}

type bucket struct {
	tokens float64
	seen   time.Time
}

// sweepInterval bounds how long the bucket of a client that went away is
// kept. Memory is therefore proportional to the clients seen within it.
const sweepInterval = time.Minute

// NewRateLimiter allows perMinute requests per key on average, with bursts of
// up to burst requests.
func NewRateLimiter(perMinute, burst int, now func() time.Time) *RateLimiter {
	return &RateLimiter{
		perSecond: float64(perMinute) / 60,
		burst:     float64(max(burst, 1)),
		now:       now,
		buckets:   map[string]bucket{},
		lastSweep: now(),
	}
}

// Allow takes one token from key's bucket. When the bucket is empty it
// reports how long until the next token.
func (l *RateLimiter) Allow(key string) (ok bool, retryAfter time.Duration) {
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sweep(now)

	b, seen := l.buckets[key]
	if !seen {
		b.tokens = l.burst
	} else {
		b.tokens = math.Min(l.burst, b.tokens+now.Sub(b.seen).Seconds()*l.perSecond)
	}
	b.seen = now

	if b.tokens < 1 {
		l.buckets[key] = b
		return false, time.Duration((1 - b.tokens) / l.perSecond * float64(time.Second))
	}
	b.tokens--
	l.buckets[key] = b
	return true, 0
}

// Tracked reports how many keys the limiter currently remembers.
func (l *RateLimiter) Tracked() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.buckets)
}

// sweep forgets buckets that have refilled completely: dropping them changes
// nothing, because a missing bucket starts full.
func (l *RateLimiter) sweep(now time.Time) {
	if now.Sub(l.lastSweep) < sweepInterval {
		return
	}
	l.lastSweep = now
	for key, b := range l.buckets {
		if b.tokens+now.Sub(b.seen).Seconds()*l.perSecond >= l.burst {
			delete(l.buckets, key)
		}
	}
}

// RateLimit refuses requests whose key has exhausted its bucket. A nil
// limiter disables the middleware.
func RateLimit(rs *Responder, limiter *RateLimiter, key func(*http.Request) string) Middleware {
	return func(next http.Handler) http.Handler {
		if limiter == nil {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if ok, retryAfter := limiter.Allow(key(r)); !ok {
				w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(retryAfter.Seconds()))))
				rs.Error(w, r, errRateLimited)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// ByClientIP keys a rate limit on the client address resolved by RequestInfo.
func ByClientIP(r *http.Request) string {
	return network(reqinfo.From(r.Context()).ClientIP)
}

// network is the /64 of an IPv6 address: that is what one subscriber gets, who
// can change the rest at will. An IPv4 address stands for itself.
func network(ip string) string {
	addr, err := netip.ParseAddr(ip)
	if err != nil || !addr.Is6() || addr.Is4In6() {
		return ip
	}
	p, _ := addr.WithZone("").Prefix(64) // 64 bits fit any IPv6 address
	return p.String()
}
