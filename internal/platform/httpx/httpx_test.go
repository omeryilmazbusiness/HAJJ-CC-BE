package httpx_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/httpx"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
)

func discardLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func decodeProblem(t *testing.T, rec *httptest.ResponseRecorder) httpx.Problem {
	t.Helper()
	if ct := rec.Header().Get("Content-Type"); ct != "application/problem+json" {
		t.Errorf("Content-Type = %q, want application/problem+json", ct)
	}
	var p httpx.Problem
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
		t.Fatalf("response is not a problem document: %v\n%s", err, rec.Body)
	}
	if p.Status != rec.Code {
		t.Errorf("problem status %d differs from HTTP status %d", p.Status, rec.Code)
	}
	return p
}

func TestResponderMapsErrorKindsToStatus(t *testing.T) {
	tests := []struct {
		err        error
		wantStatus int
		wantCode   string
	}{
		{apperr.Invalid("bad_input", "Bad input."), http.StatusBadRequest, "bad_input"},
		{apperr.Unauthenticated("no_token", "No token."), http.StatusUnauthorized, "no_token"},
		{apperr.Forbidden("nope", "Nope."), http.StatusForbidden, "nope"},
		{apperr.NotFound("missing", "Missing."), http.StatusNotFound, "missing"},
		{apperr.Conflict("clash", "Clash."), http.StatusConflict, "clash"},
		{errors.Join(errors.New("context"), apperr.NotFound("missing", "Missing.")), http.StatusNotFound, "missing"},
	}
	rsp := httpx.NewResponder(discardLogger())
	for _, tt := range tests {
		rec := httptest.NewRecorder()
		rsp.Error(rec, httptest.NewRequest(http.MethodGet, "/", nil), tt.err)

		if rec.Code != tt.wantStatus {
			t.Errorf("%v: status %d, want %d", tt.err, rec.Code, tt.wantStatus)
		}
		if p := decodeProblem(t, rec); p.Code != tt.wantCode {
			t.Errorf("%v: code %q, want %q", tt.err, p.Code, tt.wantCode)
		}
	}
}

func TestResponderHidesInternalErrors(t *testing.T) {
	var logs bytes.Buffer
	rsp := httpx.NewResponder(slog.New(slog.NewTextHandler(&logs, nil)))
	secrets := []error{
		errors.New("pq: password authentication failed for user hajjcc_api"),
		apperr.New(apperr.KindInternal, "db_down", "connection refused to 10.0.0.5"),
	}
	for _, secret := range secrets {
		logs.Reset()
		rec := httptest.NewRecorder()
		rsp.Error(rec, httptest.NewRequest(http.MethodGet, "/", nil), secret)

		p := decodeProblem(t, rec)
		if rec.Code != http.StatusInternalServerError || p.Code != "internal_error" {
			t.Errorf("status %d code %q, want 500 internal_error", rec.Code, p.Code)
		}
		if strings.Contains(rec.Body.String(), "hajjcc_api") || strings.Contains(rec.Body.String(), "10.0.0.5") {
			t.Errorf("internal detail leaked to the client: %s", rec.Body)
		}
		if !strings.Contains(logs.String(), secret.Error()) {
			t.Errorf("internal error was not logged: %s", logs.String())
		}
	}
}

func TestResponderCarriesFieldErrorsAndRequestID(t *testing.T) {
	rsp := httpx.NewResponder(discardLogger())
	handler := httpx.Chain(
		rsp.Handle(func(http.ResponseWriter, *http.Request) error {
			return apperr.Invalid("tenant_invalid", "Invalid.").WithFields(map[string]string{"slug": "is reserved"})
		}),
		httpx.RequestID(),
	)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/", nil))

	p := decodeProblem(t, rec)
	if p.Errors["slug"] != "is reserved" {
		t.Errorf("errors = %v, want the slug message", p.Errors)
	}
	if p.RequestID == "" || p.RequestID != rec.Header().Get("X-Request-ID") {
		t.Errorf("problem request_id %q does not match header %q", p.RequestID, rec.Header().Get("X-Request-ID"))
	}
}

func TestRequestID(t *testing.T) {
	var seen string
	handler := httpx.Chain(
		http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { seen = httpx.RequestIDFrom(r.Context()) }),
		httpx.RequestID(),
	)
	serve := func(inbound string) string {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		if inbound != "" {
			req.Header.Set("X-Request-ID", inbound)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if got := rec.Header().Get("X-Request-ID"); got != seen {
			t.Errorf("header %q differs from context %q", got, seen)
		}
		return seen
	}

	if got := serve("gateway-abc_123.4"); got != "gateway-abc_123.4" {
		t.Errorf("well-formed inbound id replaced with %q", got)
	}
	for _, hostile := range []string{"", "has space", "line\nbreak", strings.Repeat("a", 65), `"quoted"`} {
		got := serve(hostile)
		if got == hostile || got == "" {
			t.Errorf("inbound id %q was not replaced (got %q)", hostile, got)
		}
	}
	if a, b := serve(""), serve(""); a == b {
		t.Errorf("two requests share the generated id %q", a)
	}
}

func TestRecoverTurnsPanicIntoProblem(t *testing.T) {
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	handler := httpx.Chain(
		http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("secret internal state") }),
		httpx.RequestID(), httpx.AccessLog(log), httpx.Recover(log),
	)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/boom", nil))

	if p := decodeProblem(t, rec); rec.Code != http.StatusInternalServerError || p.Code != "internal_error" {
		t.Errorf("status %d code %q, want 500 internal_error", rec.Code, p.Code)
	}
	if strings.Contains(rec.Body.String(), "secret internal state") {
		t.Errorf("panic value leaked to the client: %s", rec.Body)
	}
	if !strings.Contains(logs.String(), "secret internal state") || !strings.Contains(logs.String(), "status=500") {
		t.Errorf("panic and failed request were not both logged:\n%s", logs.String())
	}
}

func TestAccessLogIncludesAttrsFromInnerMiddleware(t *testing.T) {
	var logs bytes.Buffer
	mux := http.NewServeMux()
	mux.HandleFunc("GET /things/{id}", func(w http.ResponseWriter, r *http.Request) {
		httpx.AddLogAttrs(r.Context(), slog.String("tenant", "acme"))
		w.WriteHeader(http.StatusTeapot)
	})
	handler := httpx.Chain(mux, httpx.RequestID(), httpx.AccessLog(slog.New(slog.NewTextHandler(&logs, nil))))

	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/things/42", nil))

	line := logs.String()
	for _, want := range []string{"status=418", "tenant=acme", "path=/things/42", `route="GET /things/{id}"`, "request_id="} {
		if !strings.Contains(line, want) {
			t.Errorf("access log lacks %s:\n%s", want, line)
		}
	}
}

func TestBearerAuth(t *testing.T) {
	const token = "0123456789abcdef0123456789abcdef"
	handler := httpx.BearerAuth(httpx.NewResponder(discardLogger()), token)(
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))

	tests := []struct {
		name, header string
		want         int
	}{
		{"correct token", "Bearer " + token, http.StatusNoContent},
		{"scheme is case-insensitive", "bearer " + token, http.StatusNoContent},
		{"no header", "", http.StatusUnauthorized},
		{"wrong token", "Bearer " + strings.Repeat("x", len(token)), http.StatusUnauthorized},
		{"prefix of the token", "Bearer " + token[:16], http.StatusUnauthorized},
		{"token with a suffix", "Bearer " + token + "x", http.StatusUnauthorized},
		{"wrong scheme", "Basic " + token, http.StatusUnauthorized},
		{"token without scheme", token, http.StatusUnauthorized},
		{"empty token", "Bearer ", http.StatusUnauthorized},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			if tt.header != "" {
				req.Header.Set("Authorization", tt.header)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != tt.want {
				t.Fatalf("status %d, want %d", rec.Code, tt.want)
			}
			if tt.want == http.StatusUnauthorized {
				if rec.Header().Get("WWW-Authenticate") != "Bearer" {
					t.Error("401 without a WWW-Authenticate challenge")
				}
				if p := decodeProblem(t, rec); p.Code != "invalid_token" {
					t.Errorf("code %q, want invalid_token", p.Code)
				}
			}
		})
	}
}

func TestDecodeJSON(t *testing.T) {
	type payload struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
	}
	decode := func(body string) (payload, error) {
		var dst payload
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		return dst, httpx.DecodeJSON(httptest.NewRecorder(), req, &dst)
	}

	got, err := decode(`{"name":"acme","count":3}`)
	if err != nil || got != (payload{Name: "acme", Count: 3}) {
		t.Fatalf("valid body: got %+v, %v", got, err)
	}

	tests := []struct {
		name, body string
		wantField  string
	}{
		{"empty body", "", ""},
		{"malformed", `{"name":`, ""},
		{"unknown field", `{"name":"acme","nmae":"typo"}`, "nmae"},
		{"wrong type", `{"name":"acme","count":"three"}`, "count"},
		{"trailing value", `{"name":"a"}{"name":"b"}`, ""},
		{"trailing garbage", `{"name":"a"} x`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := decode(tt.body)
			e, ok := apperr.As(err)
			if !ok || e.Kind != apperr.KindInvalid || e.Code != "invalid_json" {
				t.Fatalf("got %v, want invalid_json", err)
			}
			if tt.wantField != "" && e.Fields[tt.wantField] == "" {
				t.Errorf("fields = %v, want a message for %q", e.Fields, tt.wantField)
			}
		})
	}

	t.Run("oversized body becomes 413", func(t *testing.T) {
		_, err := decode(`{"name":"` + strings.Repeat("a", httpx.MaxBodyBytes) + `"}`)
		rec := httptest.NewRecorder()
		httpx.NewResponder(discardLogger()).Error(rec, httptest.NewRequest(http.MethodPost, "/", nil), err)
		if p := decodeProblem(t, rec); rec.Code != http.StatusRequestEntityTooLarge || p.Code != "body_too_large" {
			t.Errorf("status %d code %q, want 413 body_too_large", rec.Code, p.Code)
		}
	})
}

func TestRoutesAnswersUnmatchedRequestsWithProblems(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /things", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux.HandleFunc("POST /things", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusCreated) })
	mux.HandleFunc("GET /tree/", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	h := httpx.Chain(httpx.NewResponder(discardLogger()).Routes(mux), httpx.RequestID())

	serve := func(method, path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
		return rec
	}

	if rec := serve(http.MethodGet, "/things"); rec.Code != http.StatusNoContent {
		t.Errorf("matched route: status %d, want 204", rec.Code)
	}

	rec := serve(http.MethodGet, "/nope")
	if p := decodeProblem(t, rec); rec.Code != http.StatusNotFound || p.Code != "route_not_found" || p.RequestID == "" {
		t.Errorf("unknown path: status %d, problem %+v", rec.Code, p)
	}

	rec = serve(http.MethodDelete, "/things")
	if p := decodeProblem(t, rec); rec.Code != http.StatusMethodNotAllowed || p.Code != "method_not_allowed" {
		t.Errorf("wrong method: status %d, problem %+v", rec.Code, p)
	}
	allow := rec.Header().Get("Allow")
	if !strings.Contains(allow, http.MethodGet) || !strings.Contains(allow, http.MethodPost) {
		t.Errorf("Allow = %q, want it to list GET and POST", allow)
	}

	// The mux's redirect to a canonical path must survive untouched.
	rec = serve(http.MethodGet, "/tree")
	if rec.Code/100 != 3 || rec.Header().Get("Location") != "/tree/" {
		t.Errorf("redirect: status %d, Location %q; want a redirect to /tree/", rec.Code, rec.Header().Get("Location"))
	}
}
