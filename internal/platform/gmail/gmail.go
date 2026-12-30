// Package gmail sends mail through the Gmail API as one Google account. It is
// HTTP and not SMTP because the hosting plan may block outbound SMTP.
package gmail

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/mail"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	tokenURL = "https://oauth2.googleapis.com/token"
	sendURL  = "https://gmail.googleapis.com/gmail/v1/users/me/messages/send"

	// deliveredFor is how long a delivered key is remembered. Gmail has no
	// idempotency keys, so a repeated attempt is recognized here.
	deliveredFor = 24 * time.Hour
)

// Credentials belong to an OAuth client and to the account that allowed it
// the scope https://www.googleapis.com/auth/gmail.send.
type Credentials struct {
	ClientID     string
	ClientSecret string
	RefreshToken string
}

// Client is safe for concurrent use.
type Client struct {
	credentials       Credentials
	tokenURL, sendURL string
	http              *http.Client
	now               func() time.Time

	mu        sync.Mutex
	token     string
	expires   time.Time
	delivered map[string]time.Time
}

// New returns a client. A non-empty baseURL replaces Google in tests.
func New(credentials Credentials, baseURL string, now func() time.Time) *Client {
	c := &Client{
		credentials: credentials, tokenURL: tokenURL, sendURL: sendURL, now: now,
		http:      &http.Client{Timeout: 6 * time.Second},
		delivered: map[string]time.Time{},
	}
	if baseURL != "" {
		c.tokenURL, c.sendURL = baseURL+"/token", baseURL+"/send"
	}
	return c
}

// Email is a mail in plain text, with an HTML form if there is one. Gmail
// sets the sender: the account itself.
type Email struct {
	To      string
	ReplyTo string
	Subject string
	Text    string
	HTML    string
}

// Send returns nil once Gmail accepted the mail. A key that was delivered
// before is not sent again.
func (c *Client) Send(ctx context.Context, key string, email Email) error {
	if c.wasDelivered(key) {
		return nil
	}
	token, err := c.accessToken(ctx)
	if err != nil {
		return err
	}
	raw, err := message(email)
	if err != nil {
		return err
	}
	body, err := json.Marshal(map[string]string{"raw": base64.URLEncoding.EncodeToString(raw)})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.sendURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	if err := c.do(req, nil); err != nil {
		return fmt.Errorf("gmail send: %w", err)
	}
	c.mu.Lock()
	c.delivered[key] = c.now()
	c.mu.Unlock()
	return nil
}

func (c *Client) wasDelivered(key string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, at := range c.delivered {
		if c.now().Sub(at) > deliveredFor {
			delete(c.delivered, k)
		}
	}
	_, ok := c.delivered[key]
	return ok
}

// accessToken returns the current access token, or a new one shortly before
// the current one expires.
func (c *Client) accessToken(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.token != "" && c.now().Before(c.expires) {
		return c.token, nil
	}
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {c.credentials.ClientID},
		"client_secret": {c.credentials.ClientSecret},
		"refresh_token": {c.credentials.RefreshToken},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var answer struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := c.do(req, &answer); err != nil {
		return "", fmt.Errorf("gmail token: %w", err)
	}
	if answer.AccessToken == "" {
		return "", fmt.Errorf("gmail token: the answer holds no access token")
	}
	c.token = answer.AccessToken
	c.expires = c.now().Add(time.Duration(answer.ExpiresIn)*time.Second - time.Minute)
	return c.token, nil
}

func (c *Client) do(req *http.Request, into any) error {
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		reason, _ := io.ReadAll(io.LimitReader(res.Body, 1024))
		return fmt.Errorf("status %d: %s", res.StatusCode, reason)
	}
	if into == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(into)
}

// message writes the mail in RFC 5322 form. Everything variable is encoded,
// so no value can add a header.
func message(e Email) ([]byte, error) {
	var b bytes.Buffer
	for _, h := range []struct{ name, address string }{{"To", e.To}, {"Reply-To", e.ReplyTo}} {
		if h.address == "" {
			continue
		}
		address, err := mail.ParseAddress(h.address)
		if err != nil {
			return nil, fmt.Errorf("gmail: %s: %w", h.name, err)
		}
		fmt.Fprintf(&b, "%s: %s\r\n", h.name, address)
	}
	fmt.Fprintf(&b, "Subject: %s\r\n", mime.BEncoding.Encode("utf-8", strings.NewReplacer("\r", " ", "\n", " ").Replace(e.Subject)))
	b.WriteString("MIME-Version: 1.0\r\n")
	if e.HTML == "" {
		part(&b, "text/plain", e.Text)
		return b.Bytes(), nil
	}
	// Every part is base64, which cannot contain the boundary.
	const boundary = "=_hajj360_part"
	b.WriteString("Content-Type: multipart/alternative; boundary=\"" + boundary + "\"\r\n\r\n")
	b.WriteString("--" + boundary + "\r\n")
	part(&b, "text/plain", e.Text)
	b.WriteString("--" + boundary + "\r\n")
	part(&b, "text/html", e.HTML)
	b.WriteString("--" + boundary + "--\r\n")
	return b.Bytes(), nil
}

func part(b *bytes.Buffer, kind, text string) {
	b.WriteString("Content-Type: " + kind + "; charset=utf-8\r\nContent-Transfer-Encoding: base64\r\n\r\n")
	text = base64.StdEncoding.EncodeToString([]byte(text))
	for len(text) > 76 {
		b.WriteString(text[:76] + "\r\n")
		text = text[76:]
	}
	b.WriteString(text + "\r\n")
}
