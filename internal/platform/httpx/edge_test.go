package httpx_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/httpx"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/reqinfo"
)

var noContent = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })

// --- client address ----------------------------------------------------------

func prefixes(t *testing.T, cidrs ...string) []netip.Prefix {
	t.Helper()
	var out []netip.Prefix
	for _, cidr := range cidrs {
		out = append(out, netip.MustParsePrefix(cidr))
	}
	return out
}

func TestClientIPResolver(t *testing.T) {
	trusted := prefixes(t, "10.0.0.0/8", "192.168.0.0/16", "fd00::/8")
	tests := []struct {
		name      string
		trusted   []netip.Prefix
		peer      string
		forwarded []string
		want      string
	}{
		{name: "direct connection", peer: "203.0.113.7:51000", want: "203.0.113.7"},
		{name: "IPv6 peer", peer: "[2001:db8::1]:443", want: "2001:db8::1"},
		{name: "IPv4-mapped peer is unmapped", peer: "[::ffff:203.0.113.7]:443", want: "203.0.113.7"},
		{name: "peer without a port", peer: "203.0.113.7", want: "203.0.113.7"},
		{name: "unusable peer", peer: "@", want: ""},

		// Anyone can send this header. Without trusted proxies it is noise.
		{name: "header from an untrusted peer is ignored", peer: "203.0.113.7:1", forwarded: []string{"1.2.3.4"}, want: "203.0.113.7"},
		{name: "header from a peer outside the trusted networks is ignored", trusted: trusted,
			peer: "203.0.113.7:1", forwarded: []string{"1.2.3.4"}, want: "203.0.113.7"},

		{name: "one trusted proxy", trusted: trusted, peer: "10.0.0.5:1", forwarded: []string{"198.51.100.9"}, want: "198.51.100.9"},
		{name: "a chain of trusted proxies", trusted: trusted, peer: "10.0.0.5:1",
			forwarded: []string{"198.51.100.9, 192.168.1.1, 10.0.0.9"}, want: "198.51.100.9"},
		// The client wrote the left part itself; only what our proxies
		// appended is believed.
		{name: "spoofed entries left of the real client", trusted: trusted, peer: "10.0.0.5:1",
			forwarded: []string{"1.1.1.1, 198.51.100.9"}, want: "198.51.100.9"},
		{name: "header repeated across lines", trusted: trusted, peer: "10.0.0.5:1",
			forwarded: []string{"1.1.1.1", "198.51.100.9, 10.0.0.9"}, want: "198.51.100.9"},
		{name: "IPv6 through a trusted proxy", trusted: trusted, peer: "[fd00::5]:1", forwarded: []string{"2001:db8::7"}, want: "2001:db8::7"},
		{name: "trusted peer without the header", trusted: trusted, peer: "10.0.0.5:1", want: "10.0.0.5"},
		{name: "every hop is trusted", trusted: trusted, peer: "10.0.0.5:1", forwarded: []string{"10.0.0.7, 10.0.0.8"}, want: "10.0.0.5"},
		{name: "malformed entry stops the walk", trusted: trusted, peer: "10.0.0.5:1",
			forwarded: []string{"198.51.100.9, not-an-ip, 10.0.0.9"}, want: "10.0.0.5"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.RemoteAddr = tt.peer
			for _, value := range tt.forwarded {
				req.Header.Add("X-Forwarded-For", value)
			}
			if got := httpx.NewClientIPResolver(tt.trusted).Resolve(req); got != tt.want {
				t.Errorf("Resolve = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRequestInfo(t *testing.T) {
	var got reqinfo.Info
	handler := httpx.Chain(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = reqinfo.From(r.Context()) }),
		httpx.RequestID(), httpx.RequestInfo(httpx.NewClientIPResolver(nil)))

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "203.0.113.7:51000"
	req.Header.Set("X-Request-ID", "req-42")
	req.Header.Set("User-Agent", "FieldApp/1.0 \xff"+strings.Repeat("x", 400))
	handler.ServeHTTP(httptest.NewRecorder(), req)

	if got.RequestID != "req-42" || got.ClientIP != "203.0.113.7" {
		t.Errorf("unexpected request info: %+v", got)
	}
	// The user agent is client-controlled and ends up in the database.
	if len(got.UserAgent) > 256 || !strings.HasPrefix(got.UserAgent, "FieldApp/1.0 x") {
		t.Errorf("user agent must be bounded and valid text, got %d bytes: %q", len(got.UserAgent), got.UserAgent)
	}

	// Code that runs outside a request gets the zero value, not a panic.
	if info := reqinfo.From(t.Context()); info != (reqinfo.Info{}) {
		t.Errorf("request info outside a request: %+v", info)
	}
}

// --- rate limiting -----------------------------------------------------------

type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time { return c.t }

func TestRateLimiter(t *testing.T) {
	clock := &fakeClock{t: time.Date(2026, 5, 20, 6, 0, 0, 0, time.UTC)}
	limiter := httpx.NewRateLimiter(60, 3, clock.now) // one per second, bursts of three

	for i := range 3 {
		if ok, _ := limiter.Allow("a"); !ok {
			t.Fatalf("request %d of the burst was refused", i+1)
		}
	}
	ok, retryAfter := limiter.Allow("a")
	if ok || retryAfter <= 0 || retryAfter > time.Second {
		t.Fatalf("after the burst: allowed=%t, retry after %v; want a refusal of at most 1s", ok, retryAfter)
	}
	// One client's burst is not another's problem.
	if ok, _ := limiter.Allow("b"); !ok {
		t.Error("a second client was refused because of the first")
	}

	clock.t = clock.t.Add(time.Second)
	if ok, _ := limiter.Allow("a"); !ok {
		t.Error("no token after the refill interval")
	}
	if ok, _ := limiter.Allow("a"); ok {
		t.Error("the refill gave more than one token per second")
	}

	// Waiting longer than it takes to refill does not bank extra requests.
	clock.t = clock.t.Add(time.Hour)
	allowed := 0
	for range 10 {
		if ok, _ := limiter.Allow("a"); ok {
			allowed++
		}
	}
	if allowed != 3 {
		t.Errorf("%d requests allowed after a long pause, want the burst size 3", allowed)
	}
}

// Refused requests must not push the next allowed one further away, or a
// client that keeps retrying would never get through.
func TestRateLimiterRefusalsCostNothing(t *testing.T) {
	clock := &fakeClock{t: time.Date(2026, 5, 20, 6, 0, 0, 0, time.UTC)}
	limiter := httpx.NewRateLimiter(60, 1, clock.now)
	limiter.Allow("a")

	for range 5 {
		clock.t = clock.t.Add(100 * time.Millisecond)
		if ok, _ := limiter.Allow("a"); ok {
			t.Fatal("allowed before a token was available")
		}
	}
	clock.t = clock.t.Add(500 * time.Millisecond) // one second since the allowed request
	if ok, _ := limiter.Allow("a"); !ok {
		t.Error("retrying while limited delayed the next token")
	}
}

// The limiter must not remember every address it ever saw.
func TestRateLimiterForgetsIdleClients(t *testing.T) {
	clock := &fakeClock{t: time.Date(2026, 5, 20, 6, 0, 0, 0, time.UTC)}
	limiter := httpx.NewRateLimiter(60, 2, clock.now)
	for i := range 1000 {
		limiter.Allow(fmt.Sprintf("client-%d", i))
	}
	clock.t = clock.t.Add(5 * time.Minute)
	limiter.Allow("someone")
	if n := limiter.Tracked(); n != 1 {
		t.Errorf("%d clients are still tracked after they went idle, want 1", n)
	}
}

func TestRateLimitMiddleware(t *testing.T) {
	clock := &fakeClock{t: time.Date(2026, 5, 20, 6, 0, 0, 0, time.UTC)}
	rsp := httpx.NewResponder(discardLogger())
	handler := httpx.Chain(noContent,
		httpx.RequestInfo(httpx.NewClientIPResolver(nil)),
		httpx.RateLimit(rsp, httpx.NewRateLimiter(6, 2, clock.now), httpx.ByClientIP)) // one per 10s

	call := func(peer string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/", nil)
		req.RemoteAddr = peer
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	for range 2 {
		if rec := call("203.0.113.7:1000"); rec.Code != http.StatusNoContent {
			t.Fatalf("within the burst: status %d", rec.Code)
		}
	}
	// The same client on another source port is still the same client.
	rec := call("203.0.113.7:2000")
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status %d, want 429", rec.Code)
	}
	if p := decodeProblem(t, rec); p.Code != "rate_limited" {
		t.Errorf("code %q, want rate_limited", p.Code)
	}
	if got := rec.Header().Get("Retry-After"); got != "10" {
		t.Errorf("Retry-After = %q, want 10 (whole seconds, rounded up)", got)
	}
	if rec := call("203.0.113.8:1000"); rec.Code != http.StatusNoContent {
		t.Errorf("another address: status %d", rec.Code)
	}

	// No limiter configured means no limit, not a crash.
	open := httpx.RateLimit(rsp, nil, httpx.ByClientIP)(noContent)
	for range 100 {
		rec := httptest.NewRecorder()
		open.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		if rec.Code != http.StatusNoContent {
			t.Fatalf("disabled limiter refused a request: %d", rec.Code)
		}
	}
}

// --- CORS --------------------------------------------------------------------

func TestNewCORSPolicyRejectsMalformedOrigins(t *testing.T) {
	for _, origin := range []string{
		"app.example.com", "https://", "ftp://app.example.com", "https://app.example.com/", "https://app.example.com/path",
		"https://*", "https://app.*.example.com", "https://*.*.example.com", "*", "null",
	} {
		if _, err := httpx.NewCORSPolicy([]string{origin}); err == nil {
			t.Errorf("origin %q was accepted", origin)
		}
	}
}

func TestCORS(t *testing.T) {
	policy, err := httpx.NewCORSPolicy([]string{"https://app.hajj360.app", "https://*.hajj360.app", "http://localhost:5173"})
	if err != nil {
		t.Fatal(err)
	}
	handler := httpx.CORS(policy)(noContent)
	get := func(origin string) http.Header {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("origin %q: the request did not reach the handler (status %d)", origin, rec.Code)
		}
		return rec.Header()
	}

	allowed := []string{
		"https://app.hajj360.app", "https://acme.hajj360.app", "https://ACME.hajj360.app", "http://localhost:5173",
	}
	for _, origin := range allowed {
		h := get(origin)
		if got := h.Get("Access-Control-Allow-Origin"); got != origin {
			t.Errorf("origin %q: Access-Control-Allow-Origin = %q", origin, got)
		}
		if h.Get("Vary") != "Origin" {
			t.Errorf("origin %q: the response must vary on Origin", origin)
		}
		if !strings.Contains(h.Get("Access-Control-Expose-Headers"), "Retry-After") {
			t.Errorf("origin %q: Retry-After is not readable by the page", origin)
		}
		// Tokens travel in the Authorization header. Allowing credentials
		// would only open the door to cookie-based attacks.
		if h.Get("Access-Control-Allow-Credentials") != "" {
			t.Errorf("origin %q: credentials must not be allowed", origin)
		}
	}

	denied := []string{
		"https://evil.example", "https://hajj360.app", "https://a.b.hajj360.app", "https://evilhajj360.app",
		"http://acme.hajj360.app", "https://acme.hajj360.app.evil.example", "https://acme.hajj360.app:8443",
		"http://localhost:3000", "null", "https://app.hajj360.app.",
	}
	for _, origin := range denied {
		h := get(origin)
		if got := h.Get("Access-Control-Allow-Origin"); got != "" {
			t.Errorf("origin %q was allowed (%q)", origin, got)
		}
		if h.Get("Vary") != "Origin" {
			t.Errorf("origin %q: a refusal depends on the origin too, caches must know", origin)
		}
	}

	// Not a browser: nothing to add.
	if h := get(""); h.Get("Vary") != "" || h.Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("a request without Origin got CORS headers: %v", h)
	}
}

func TestCORSPreflight(t *testing.T) {
	policy, _ := httpx.NewCORSPolicy([]string{"https://app.hajj360.app"})
	reached := false
	handler := httpx.CORS(policy)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))

	preflight := func(origin string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodOptions, "/api/v1/roles", nil)
		req.Header.Set("Origin", origin)
		req.Header.Set("Access-Control-Request-Method", "PUT")
		req.Header.Set("Access-Control-Request-Headers", "authorization, content-type, x-tenant")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	rec := preflight("https://app.hajj360.app")
	if rec.Code != http.StatusNoContent || reached {
		t.Fatalf("status %d, reached handler = %t; a preflight is answered by the middleware", rec.Code, reached)
	}
	h := rec.Header()
	for _, method := range []string{"GET", "POST", "PUT", "DELETE"} {
		if !strings.Contains(h.Get("Access-Control-Allow-Methods"), method) {
			t.Errorf("%s is not allowed across origins", method)
		}
	}
	for _, header := range []string{"Authorization", "Content-Type", "X-Tenant"} {
		if !strings.Contains(h.Get("Access-Control-Allow-Headers"), header) {
			t.Errorf("the %s header is not allowed across origins", header)
		}
	}
	if h.Get("Access-Control-Max-Age") == "" {
		t.Error("preflights are not cacheable: every request would cost two round trips")
	}

	// A preflight from elsewhere gets no permission; the browser stops there.
	rec = preflight("https://evil.example")
	if rec.Header().Get("Access-Control-Allow-Origin") != "" || rec.Header().Get("Access-Control-Allow-Methods") != "" {
		t.Errorf("a foreign origin's preflight was granted: %v", rec.Header())
	}

	// OPTIONS without the preflight header is an ordinary request.
	reached = false
	req := httptest.NewRequest(http.MethodOptions, "/", nil)
	req.Header.Set("Origin", "https://app.hajj360.app")
	handler.ServeHTTP(httptest.NewRecorder(), req)
	if !reached {
		t.Error("a plain OPTIONS request was swallowed as a preflight")
	}
}

// An empty allow-list is the default, and it must mean "nobody".
func TestCORSDeniesEverythingByDefault(t *testing.T) {
	policy, err := httpx.NewCORSPolicy(nil)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Origin", "https://app.hajj360.app")
	rec := httptest.NewRecorder()
	httpx.CORS(policy)(noContent).ServeHTTP(rec, req)
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("an empty policy allowed %q", got)
	}
}

// --- permissions -------------------------------------------------------------

func TestRequirePermission(t *testing.T) {
	rsp := httpx.NewResponder(discardLogger())
	guard := httpx.RequirePermission(rsp, authz.RoleManage, authz.UserProvisionChild)(noContent)

	tests := []struct {
		name      string
		principal *authz.Principal
		want      int
		wantCode  string
	}{
		{"holds the first permission", &authz.Principal{Granted: []authz.Permission{authz.RoleManage}}, http.StatusNoContent, ""},
		{"holds the alternative", &authz.Principal{Granted: []authz.Permission{authz.UserProvisionChild}}, http.StatusNoContent, ""},
		{"administrator", &authz.Principal{FullAccess: true}, http.StatusNoContent, ""},
		{"holds something else", &authz.Principal{Granted: []authz.Permission{authz.TaskCreate}}, http.StatusForbidden, "permission_denied"},
		{"holds nothing", &authz.Principal{}, http.StatusForbidden, "permission_denied"},
		// Wiring the guard without authentication must fail closed.
		{"not authenticated", nil, http.StatusUnauthorized, "invalid_token"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			if tt.principal != nil {
				req = req.WithContext(authz.With(req.Context(), *tt.principal))
			}
			rec := httptest.NewRecorder()
			guard.ServeHTTP(rec, req)
			if rec.Code != tt.want {
				t.Fatalf("status %d, want %d", rec.Code, tt.want)
			}
			if tt.wantCode != "" {
				if p := decodeProblem(t, rec); p.Code != tt.wantCode {
					t.Errorf("code %q, want %q", p.Code, tt.wantCode)
				}
			}
		})
	}
}

func TestRateLimitedMapsTo429(t *testing.T) {
	rec := httptest.NewRecorder()
	httpx.NewResponder(discardLogger()).Error(rec, httptest.NewRequest(http.MethodGet, "/", nil),
		apperr.RateLimited("slow_down", "Slow down."))
	if rec.Code != http.StatusTooManyRequests {
		t.Errorf("status %d, want 429", rec.Code)
	}
}
