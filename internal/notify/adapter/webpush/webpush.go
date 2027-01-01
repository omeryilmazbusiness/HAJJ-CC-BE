// Package webpush sends messages to phones by way of the makers of their
// browsers: Web Push (RFC 8030), encrypted for the phone alone (RFC 8291) and
// signed by this server (VAPID, RFC 8292). It takes no account anywhere.
package webpush

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/notify/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/notify/domain"
)

var b64 = base64.RawURLEncoding

// Keys signs messages as coming from this server.
type Keys struct{ private *ecdsa.PrivateKey }

// KeysFrom makes the keys from a secret that the server has anyway: the same
// secret always gives the same keys.
func KeysFrom(secret string) (*Keys, error) {
	if secret == "" {
		return nil, errors.New("webpush: no secret to make the keys from")
	}
	for i := range 8 {
		raw, err := hkdf.Key(sha256.New, []byte(secret), nil, "hajj-cc web push "+strconv.Itoa(i), 32)
		if err != nil {
			return nil, err
		}
		key, err := ecdh.P256().NewPrivateKey(raw)
		if err != nil {
			continue // as good as never: not a number below the order of the curve
		}
		pub := key.PublicKey().Bytes()
		return &Keys{private: &ecdsa.PrivateKey{
			PublicKey: ecdsa.PublicKey{
				Curve: elliptic.P256(), X: new(big.Int).SetBytes(pub[1:33]), Y: new(big.Int).SetBytes(pub[33:]),
			},
			D: new(big.Int).SetBytes(raw),
		}}, nil
	}
	return nil, errors.New("webpush: no key came out of the secret")
}

// Public is what a browser asks for before it takes messages.
func (k *Keys) Public() string {
	key, err := k.private.PublicKey.ECDH()
	if err != nil {
		return ""
	}
	return b64.EncodeToString(key.Bytes())
}

const (
	// The services accept a signature for at most a day and dislike a new one
	// with every message.
	signedFor  = 12 * time.Hour
	signAgain  = time.Hour
	recordSize = 4096
	// maxText keeps the whole message below the 4 KB that every service takes.
	maxText = 3000
)

// Client sends messages.
type Client struct {
	keys    *Keys
	contact string
	http    *http.Client
	now     func() time.Time

	mu     sync.Mutex
	signed map[string]signature
}

type signature struct {
	token string
	until time.Time
}

// New returns a client. contact is an https or mailto address where the
// services can reach whoever runs this server; transport nil is the default.
func New(keys *Keys, contact string, transport http.RoundTripper, now func() time.Time) *Client {
	return &Client{
		keys: keys, contact: contact, now: now, signed: map[string]signature{},
		http: &http.Client{
			Timeout: 10 * time.Second, Transport: transport,
			// The address was checked; where it points on to was not.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

// Send hands over one message.
func (c *Client) Send(ctx context.Context, m domain.Message) error {
	text, err := json.Marshal(map[string]any{
		"title": m.Title, "body": m.Body, "kind": m.About, "id": m.Subject, "urgent": m.Urgent, "language": domain.Language(m.Device.Language),
	})
	if err != nil {
		return err
	}
	if len(text) > maxText {
		return fmt.Errorf("%w: %d bytes", app.ErrRefused, len(text))
	}
	body, err := seal(text, m.Device.P256dh, m.Device.Auth)
	if err != nil {
		return fmt.Errorf("%w: %w", app.ErrRefused, err)
	}
	sign, err := c.sign(m.Device.Endpoint)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.Device.Endpoint, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("%w: bad address", app.ErrRefused)
	}
	req.Header.Set("Authorization", sign)
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("TTL", strconv.Itoa(int(domain.KeepFor.Seconds())))
	// Everything that is sent is shown, so none of it waits for the phone to wake up.
	req.Header.Set("Urgency", "high")
	res, err := c.http.Do(req)
	if err != nil {
		// The address is a secret of the phone: it stays out of the error.
		var u *url.Error
		if errors.As(err, &u) {
			err = u.Err
		}
		return fmt.Errorf("web push: %w", err)
	}
	defer res.Body.Close()
	reason, _ := io.ReadAll(io.LimitReader(res.Body, 300))
	switch {
	case res.StatusCode/100 == 2:
		return nil
	case res.StatusCode == http.StatusNotFound, res.StatusCode == http.StatusGone:
		return app.ErrGone
	case res.StatusCode == http.StatusTooManyRequests, res.StatusCode >= 500:
		return fmt.Errorf("web push: %s answers %d: %s", req.URL.Host, res.StatusCode, reason)
	}
	return fmt.Errorf("%w: %s answers %d: %s", app.ErrRefused, req.URL.Host, res.StatusCode, reason)
}

// sign returns the Authorization header for the service behind an address.
func (c *Client) sign(endpoint string) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", fmt.Errorf("%w: bad address", app.ErrRefused)
	}
	origin := u.Scheme + "://" + u.Host
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if s, ok := c.signed[origin]; ok && now.Before(s.until) {
		return s.token, nil
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodES256, jwt.MapClaims{
		"aud": origin, "exp": now.Add(signedFor).Unix(), "sub": c.contact,
	}).SignedString(c.keys.private)
	if err != nil {
		return "", fmt.Errorf("sign web push: %w", err)
	}
	s := signature{token: "vapid t=" + token + ", k=" + c.keys.Public(), until: now.Add(signAgain)}
	c.signed[origin] = s
	return s.token, nil
}

// seal encrypts text so that only the phone can read it.
func seal(text, phoneKey, auth []byte) ([]byte, error) {
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	return sealWith(key, salt, text, phoneKey, auth)
}

// sealWith is RFC 8291 section 3.4, with one record of RFC 8188.
func sealWith(key *ecdh.PrivateKey, salt, text, phoneKey, auth []byte) ([]byte, error) {
	phone, err := ecdh.P256().NewPublicKey(phoneKey)
	if err != nil {
		return nil, err
	}
	shared, err := key.ECDH(phone)
	if err != nil {
		return nil, err
	}
	own := key.PublicKey().Bytes()
	secret, err := hkdf.Key(sha256.New, shared, auth, "WebPush: info\x00"+string(phoneKey)+string(own), 32)
	if err != nil {
		return nil, err
	}
	cek, err := hkdf.Key(sha256.New, secret, salt, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, err
	}
	nonce, err := hkdf.Key(sha256.New, secret, salt, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	out := append([]byte{}, salt...)
	out = binary.BigEndian.AppendUint32(out, recordSize)
	out = append(out, byte(len(own)))
	out = append(out, own...)
	// 2 marks the last record.
	return gcm.Seal(out, nonce, append(append([]byte{}, text...), 2), nil), nil
}
