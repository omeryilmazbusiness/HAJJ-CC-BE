package app

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/domain"
)

const (
	sessionKeyPrefix = "qms:sess:"
	rlIPQRPrefix     = "qms:rl:ipqr:"
	rlQRPrefix       = "qms:rl:qr:"
	defaultSessTTL   = 8 * time.Minute
)

// ErrKVMiss is returned by OneTimeStore when a key is absent or expired.
var ErrKVMiss = errors.New("qms: kv miss")

// OneTimeStore is the port for short-lived sessions and shared rate counters.
// Redis in production; in-process memory for tests / single-node dev.
type OneTimeStore interface {
	SetNX(ctx context.Context, key, value string, ttl time.Duration) (ok bool, err error)
	Get(ctx context.Context, key string) (value string, err error)
	GetDel(ctx context.Context, key string) (value string, err error)
	Incr(ctx context.Context, key string, ttl time.Duration) (int64, error)
}

// ReportSession is the short-lived one-time capability for upload + submit.
type ReportSession struct {
	ID        uuid.UUID `json:"id"`
	Token     string    `json:"-"`
	TenantID  uuid.UUID `json:"tenant_id"`
	LabelID   uuid.UUID `json:"label_id"`
	QRToken   string    `json:"qr_token"`
	Mode      string    `json:"mode"`
	ClientIP  string    `json:"client_ip"`
	ExpiresAt time.Time `json:"expires_at"`
}

// SessionConfig tunes public report handshake and abuse limits.
type SessionConfig struct {
	TTL           time.Duration
	UploadTTL     time.Duration
	IPQRLimit     int
	QRGlobalLimit int
	MaxPhotoBytes int64
}

func (c SessionConfig) withDefaults() SessionConfig {
	if c.TTL <= 0 {
		c.TTL = defaultSessTTL
	}
	if c.UploadTTL <= 0 {
		c.UploadTTL = 90 * time.Second
	}
	if c.IPQRLimit <= 0 {
		c.IPQRLimit = 10
	}
	if c.QRGlobalLimit <= 0 {
		c.QRGlobalLimit = 60
	}
	if c.MaxPhotoBytes <= 0 {
		c.MaxPhotoBytes = domain.PublicMaxPhotoBytes
	}
	return c
}

// PublicTempUploader issues quarantine keys bound to a session id.
type PublicTempUploader interface {
	PresignTemp(ctx context.Context, tenantID, sessionID uuid.UUID, contentType string, ttl time.Duration) (*PublicPresignResult, error)
	EnsureTemp(ctx context.Context, tenantID uuid.UUID, objectKey string, maxBytes int64) error
	CheckTempKey(tenantID uuid.UUID, objectKey string) error
}

// BotGuard verifies Turnstile (or a test bypass).
type BotGuard interface {
	Verify(ctx context.Context, responseToken, remoteIP string) error
}

// EnableHardenedPublic wires one-time sessions, bot checks and quarantine uploads.
func (s *Issues) EnableHardenedPublic(
	scan ScanSite,
	store OneTimeStore,
	bots BotGuard,
	uploads PublicTempUploader,
	ready ReadyIssueStore,
	cfg SessionConfig,
) *Issues {
	s.scan = scan
	s.kv = store
	s.bots = bots
	s.tempUploads = uploads
	s.ready = ready
	s.sessionCfg = cfg.withDefaults()
	return s
}

// OpenReportSession validates QR + Turnstile (+ STRICT code) and returns a one-time session.
func (s *Issues) OpenReportSession(ctx context.Context, qrToken, turnstileToken, strictCode, clientIP string) (*ReportSession, error) {
	if s.kv == nil {
		return nil, domain.ErrSessionRequired
	}
	site, err := s.requireReportSite(ctx, qrToken)
	if err != nil {
		return nil, err
	}
	if err := s.enforcePublicLimits(ctx, clientIP, qrToken); err != nil {
		return nil, err
	}
	if s.bots != nil {
		if err := s.bots.Verify(ctx, turnstileToken, clientIP); err != nil {
			return nil, domain.ErrTurnstileFailed
		}
	}
	if site.AccessMode == "strict" {
		want := strings.TrimSpace(site.StrictCode)
		got := strings.TrimSpace(strictCode)
		if want == "" || got == "" || !strings.EqualFold(want, got) {
			return nil, domain.ErrStrictChallenge
		}
	}
	id, err := s.newID()
	if err != nil {
		return nil, err
	}
	tok, err := newSessionToken()
	if err != nil {
		return nil, err
	}
	sess := &ReportSession{
		ID: id, Token: tok, TenantID: site.TenantID, LabelID: site.LabelID,
		QRToken: qrToken, Mode: site.AccessMode, ClientIP: clientIP,
		ExpiresAt: s.now().UTC().Add(s.sessionCfg.TTL),
	}
	raw, err := json.Marshal(sess)
	if err != nil {
		return nil, err
	}
	ok, err := s.kv.SetNX(ctx, sessionKeyPrefix+tok, string(raw), s.sessionCfg.TTL)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, domain.ErrSessionInvalid
	}
	return sess, nil
}

// PeekReportSession reads the session without consuming it (upload-intent).
func (s *Issues) PeekReportSession(ctx context.Context, sessionToken, qrToken string) (*ReportSession, error) {
	sess, err := s.loadSession(ctx, sessionToken)
	if err != nil {
		return nil, err
	}
	if sess.QRToken != strings.TrimSpace(qrToken) {
		return nil, domain.ErrSessionInvalid
	}
	return sess, nil
}

// ConsumeReportSession atomically burns the one-time session (submit).
func (s *Issues) ConsumeReportSession(ctx context.Context, sessionToken, qrToken string) (*ReportSession, error) {
	if s.kv == nil {
		return nil, domain.ErrSessionRequired
	}
	raw, err := s.kv.GetDel(ctx, sessionKeyPrefix+strings.TrimSpace(sessionToken))
	if errors.Is(err, ErrKVMiss) {
		return nil, domain.ErrSessionInvalid
	}
	if err != nil {
		return nil, err
	}
	var sess ReportSession
	if err := json.Unmarshal([]byte(raw), &sess); err != nil {
		return nil, domain.ErrSessionInvalid
	}
	if sess.QRToken != strings.TrimSpace(qrToken) || sess.ExpiresAt.Before(s.now().UTC()) {
		return nil, domain.ErrSessionInvalid
	}
	return &sess, nil
}

func (s *Issues) loadSession(ctx context.Context, sessionToken string) (*ReportSession, error) {
	if s.kv == nil {
		return nil, domain.ErrSessionRequired
	}
	raw, err := s.kv.Get(ctx, sessionKeyPrefix+strings.TrimSpace(sessionToken))
	if errors.Is(err, ErrKVMiss) {
		return nil, domain.ErrSessionInvalid
	}
	if err != nil {
		return nil, err
	}
	var sess ReportSession
	if err := json.Unmarshal([]byte(raw), &sess); err != nil {
		return nil, domain.ErrSessionInvalid
	}
	if sess.ExpiresAt.Before(s.now().UTC()) {
		return nil, domain.ErrSessionInvalid
	}
	return &sess, nil
}

func (s *Issues) enforcePublicLimits(ctx context.Context, ip, qrToken string) error {
	if s.kv == nil {
		return nil
	}
	ip = strings.TrimSpace(ip)
	qrToken = strings.TrimSpace(qrToken)
	ttl := time.Minute
	if ip != "" {
		n, err := s.kv.Incr(ctx, rlIPQRPrefix+ip+":"+qrToken, ttl)
		if err != nil {
			return err
		}
		if int(n) > s.sessionCfg.IPQRLimit {
			return domain.ErrRateLimitedPublic
		}
	}
	n, err := s.kv.Incr(ctx, rlQRPrefix+qrToken, ttl)
	if err != nil {
		return err
	}
	if int(n) > s.sessionCfg.QRGlobalLimit {
		return domain.ErrRateLimitedPublic
	}
	return nil
}

func newSessionToken() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b[:]), nil
}
