// Package turnstile verifies Cloudflare Turnstile tokens server-side.
package turnstile

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const siteverifyURL = "https://challenges.cloudflare.com/turnstile/v0/siteverify"

// ErrFailed is returned when the challenge is missing or rejected.
var ErrFailed = fmt.Errorf("turnstile: verification failed")

// Verifier checks a Turnstile response token.
type Verifier interface {
	Verify(ctx context.Context, responseToken, remoteIP string) error
}

// Cloudflare talks to siteverify.
type Cloudflare struct {
	Secret string
	Client *http.Client
}

// Verify posts the token to Cloudflare. Empty secret rejects (misconfiguration).
func (c Cloudflare) Verify(ctx context.Context, responseToken, remoteIP string) error {
	responseToken = strings.TrimSpace(responseToken)
	if responseToken == "" || strings.TrimSpace(c.Secret) == "" {
		return ErrFailed
	}
	client := c.Client
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	form := url.Values{}
	form.Set("secret", c.Secret)
	form.Set("response", responseToken)
	if remoteIP != "" {
		form.Set("remoteip", remoteIP)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, siteverifyURL, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	var body struct {
		Success bool `json:"success"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		return fmt.Errorf("turnstile decode: %w", err)
	}
	if !body.Success {
		return ErrFailed
	}
	return nil
}

// Bypass always succeeds. Development / tests only.
type Bypass struct{}

func (Bypass) Verify(context.Context, string, string) error { return nil }
