// Package resend sends mail through the Resend HTTP API. It is HTTP and not
// SMTP because the hosting plan may block outbound SMTP.
package resend

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

const endpoint = "https://api.resend.com/emails"

// Client sends with one account's key.
type Client struct {
	APIKey string
	// Endpoint replaces the Resend API in tests.
	Endpoint string
	HTTP     *http.Client
}

// Email is a plain-text mail.
type Email struct {
	From    string `json:"from"`
	To      string `json:"to"`
	ReplyTo string `json:"reply_to,omitempty"`
	Subject string `json:"subject"`
	Text    string `json:"text"`
}

// Send returns nil once Resend accepted the mail. Within 24 hours the same
// idempotency key delivers only once.
func (c Client) Send(ctx context.Context, idempotencyKey string, mail Email) error {
	body, err := json.Marshal(mail)
	if err != nil {
		return err
	}
	url := c.Endpoint
	if url == "" {
		url = endpoint
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.APIKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", idempotencyKey)
	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("resend: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		reason, _ := io.ReadAll(io.LimitReader(res.Body, 1024))
		return fmt.Errorf("resend: status %d: %s", res.StatusCode, reason)
	}
	return nil
}
