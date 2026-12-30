// Package turnstile verifies Cloudflare Turnstile tokens server-side.
package turnstile

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

const siteverifyURL = "https://challenges.cloudflare.com/turnstile/v0/siteverify"

// ErrFailed is returned when the challenge is missing or rejected.
var ErrFailed = fmt.Errorf("turnstile: verification failed")

// Verifier checks a Turnstile response token.
type Verifier interface {
	Verify(ctx context.Context, responseToken, remoteIP string) error
}

// maxTokenLength is the longest token Cloudflare issues.
const maxTokenLength = 2048

// Cloudflare talks to siteverify.
type Cloudflare struct {
	Secret string
	// URL replaces the address of Cloudflare in tests.
	URL    string
	Client *http.Client
	Log    *slog.Logger
}

// Verify asks Cloudflare whether the token is genuine and unused. Empty secret
// rejects (misconfiguration).
//
// When Cloudflare cannot answer, twice, the caller passes: an outage there must
// not keep people from reporting smoke, whoever sends cannot bring it about,
// and the rate limits still hold.
func (c Cloudflare) Verify(ctx context.Context, responseToken, remoteIP string) error {
	responseToken = strings.TrimSpace(responseToken)
	if responseToken == "" || len(responseToken) > maxTokenLength || strings.TrimSpace(c.Secret) == "" {
		return ErrFailed
	}
	form := url.Values{}
	form.Set("secret", c.Secret)
	form.Set("response", responseToken)
	// A token counts once; the key makes the second try the same request.
	form.Set("idempotency_key", uuid.NewString())
	if remoteIP != "" {
		form.Set("remoteip", remoteIP)
	}
	log := c.Log
	if log == nil {
		log = slog.Default()
	}
	var err error
	for range 2 {
		var codes []string
		var ok bool
		if ok, codes, err = c.ask(ctx, form); err == nil {
			if ok {
				return nil
			}
			if slices.Contains(codes, "invalid-input-secret") || slices.Contains(codes, "missing-input-secret") {
				log.ErrorContext(ctx, "turnstile: TURNSTILE_SECRET is wrong, every public report is refused")
			}
			return ErrFailed
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	log.WarnContext(ctx, "turnstile: Cloudflare cannot be reached, a public report passes unchecked", "error", err)
	return nil
}

// ask sends one request. An error means that Cloudflare gave no verdict.
func (c Cloudflare) ask(ctx context.Context, form url.Values) (ok bool, codes []string, err error) {
	address := c.URL
	if address == "" {
		address = siteverifyURL
	}
	client := c.Client
	if client == nil {
		client = &http.Client{Timeout: 4 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, strings.NewReader(form.Encode()))
	if err != nil {
		return false, nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := client.Do(req)
	if err != nil {
		return false, nil, err
	}
	defer res.Body.Close()
	if res.StatusCode >= http.StatusInternalServerError {
		return false, nil, fmt.Errorf("turnstile: status %d", res.StatusCode)
	}
	var body struct {
		Success    bool     `json:"success"`
		ErrorCodes []string `json:"error-codes"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&body); err != nil {
		return false, nil, fmt.Errorf("turnstile decode: %w", err)
	}
	if !body.Success && slices.Contains(body.ErrorCodes, "internal-error") {
		return false, nil, fmt.Errorf("turnstile: internal-error")
	}
	return body.Success, body.ErrorCodes, nil
}

// Bypass always succeeds. Development / tests only.
type Bypass struct{}

func (Bypass) Verify(context.Context, string, string) error { return nil }
