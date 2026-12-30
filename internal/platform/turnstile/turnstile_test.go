package turnstile

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestVerify(t *testing.T) {
	type answer struct {
		status int
		body   string
	}
	yes, no := answer{200, `{"success":true}`}, answer{200, `{"success":false,"error-codes":["timeout-or-duplicate"]}`}
	broken, inner := answer{502, `<html>`}, answer{200, `{"success":false,"error-codes":["internal-error"]}`}
	for name, tc := range map[string]struct {
		token   string
		answers []answer
		want    error
		asked   int
	}{
		"genuine":                 {"t", []answer{yes}, nil, 1},
		"used or made up":         {"t", []answer{no}, ErrFailed, 1},
		"wrong secret":            {"t", []answer{{400, `{"success":false,"error-codes":["invalid-input-secret"]}`}}, ErrFailed, 1},
		"none":                    {" ", nil, ErrFailed, 0},
		"too long":                {strings.Repeat("x", maxTokenLength+1), nil, ErrFailed, 0},
		"second try is genuine":   {"t", []answer{broken, yes}, nil, 2},
		"second try is refused":   {"t", []answer{inner, no}, ErrFailed, 2},
		"Cloudflare is not there": {"t", []answer{broken, inner}, nil, 2},
	} {
		t.Run(name, func(t *testing.T) {
			var keys []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.PostFormValue("secret") != "s" || r.PostFormValue("response") != "t" || r.PostFormValue("remoteip") != "192.0.2.1" {
					t.Errorf("form = %v", r.PostForm)
				}
				a := tc.answers[len(keys)]
				keys = append(keys, r.PostFormValue("idempotency_key"))
				w.WriteHeader(a.status)
				_, _ = io.WriteString(w, a.body)
			}))
			defer srv.Close()
			c := Cloudflare{Secret: "s", URL: srv.URL, Log: slog.New(slog.DiscardHandler)}
			if err := c.Verify(context.Background(), tc.token, "192.0.2.1"); !errors.Is(err, tc.want) {
				t.Errorf("Verify = %v, want %v", err, tc.want)
			}
			if len(keys) != tc.asked || len(keys) == 2 && (keys[0] == "" || keys[0] != keys[1]) {
				t.Errorf("asked with keys %v, want %d times with the same", keys, tc.asked)
			}
		})
	}
	if err := (Cloudflare{}).Verify(context.Background(), "t", ""); !errors.Is(err, ErrFailed) {
		t.Errorf("without a secret: %v", err)
	}
}
