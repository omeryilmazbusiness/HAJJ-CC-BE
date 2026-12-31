package app

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/bits"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/domain"
)

const (
	sessionKeyPrefix = "qms:sess:"
	rlIPQRPrefix     = "qms:rl:ipqr:"
	rlQRPrefix       = "qms:rl:qr:"
	proofUsedPrefix  = "qms:pow:used:"
	proofQRPrefix    = "qms:pow:qr:"
	proofIPPrefix    = "qms:pow:ip:"
	busyIPPrefix     = "qms:pow:busy:"
	uploadsPrefix    = "qms:up:"
	defaultSessTTL   = 8 * time.Minute
	// proofTTL outlives every challenge.
	proofTTL = 15 * time.Minute
	// So many challenges a minute are normal: for one sticker, and for one
	// address, which a whole camp may share. Above that the work doubles with
	// each doubling.
	calmQR, calmIP = 10, 60
	// The same for the sessions that an address has opened in the last hour. High,
	// because a mobile network puts thousands of phones behind one address.
	calmHour = 600
	// ownShare is how much of a sticker's minute an address can always use, however
	// busy others keep the sticker: some four reports.
	ownShare = 8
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
	PresignTemp(ctx context.Context, tenantID, sessionID uuid.UUID, contentType string, size int64, ttl time.Duration) (*PublicPresignResult, error)
	EnsureTemp(ctx context.Context, tenantID uuid.UUID, objectKey string, maxBytes int64) error
	CheckTempKey(tenantID uuid.UUID, objectKey string) error
}

// BotGuard makes sending by the thousand expensive: each session costs a proof
// of work for the scanned label.
type BotGuard interface {
	// Challenge returns the task, harder by extra doublings.
	Challenge(subject string, extra int) (string, error)
	// Check returns an id that is the same for all proofs of one challenge.
	Check(subject, proof string) (id string, err error)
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

// ReportChallenge returns the task to solve before OpenReportSession. The more
// of them are asked for, the harder they get.
func (s *Issues) ReportChallenge(ctx context.Context, qrToken, clientIP string) (string, error) {
	if s.kv == nil || s.bots == nil {
		return "", domain.ErrSessionRequired
	}
	if _, err := s.requireReportSite(ctx, qrToken); err != nil {
		return "", err
	}
	qrToken = strings.TrimSpace(qrToken)
	n, err := s.kv.Incr(ctx, proofQRPrefix+qrToken, time.Minute)
	if err != nil {
		return "", err
	}
	extra := doublings(n, calmQR)
	if ip := strings.TrimSpace(clientIP); ip != "" {
		if n, err = s.kv.Incr(ctx, proofIPPrefix+ip, time.Minute); err != nil {
			return "", err
		}
		extra = max(extra, doublings(n, calmIP))
		busy, err := s.kv.Get(ctx, busyIPPrefix+ip)
		if err != nil && !errors.Is(err, ErrKVMiss) {
			return "", err
		}
		sent, _ := strconv.ParseInt(busy, 10, 64)
		extra = max(extra, doublings(sent+1, calmHour))
	}
	return s.bots.Challenge(qrToken, extra)
}

// doublings is how many times n is twice as much as calm, rounded up.
func doublings(n, calm int64) int {
	return bits.Len64(uint64(max(n-1, 0) / calm))
}

// useProof accepts each challenge once.
func (s *Issues) useProof(ctx context.Context, qrToken, proof string) error {
	id, err := s.bots.Check(strings.TrimSpace(qrToken), proof)
	if err != nil {
		return domain.ErrProofFailed
	}
	first, err := s.kv.SetNX(ctx, proofUsedPrefix+id, "1", proofTTL)
	if err != nil {
		return err
	}
	if !first {
		return domain.ErrProofFailed
	}
	return nil
}

// OpenReportSession validates QR + proof of work (+ STRICT code) and returns a one-time session.
func (s *Issues) OpenReportSession(ctx context.Context, qrToken, proof, strictCode, clientIP string) (*ReportSession, error) {
	if s.kv == nil {
		return nil, domain.ErrSessionRequired
	}
	site, err := s.requireReportSite(ctx, qrToken)
	if err != nil {
		return nil, err
	}
	share, err := s.enforcePublicLimits(ctx, clientIP, qrToken)
	if err != nil {
		return nil, err
	}
	if s.bots != nil {
		if err := s.useProof(ctx, qrToken, proof); err != nil {
			return nil, err
		}
	}
	// Only now: whoever has not done the work must not use up the sticker for others.
	if err := s.countSession(ctx, clientIP, qrToken, share); err != nil {
		return nil, err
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

// enforcePublicLimits limits what one address does with one sticker, and returns
// how much it has done with it in this minute.
func (s *Issues) enforcePublicLimits(ctx context.Context, ip, qrToken string) (int, error) {
	if s.kv == nil {
		return 0, nil
	}
	ip = strings.TrimSpace(ip)
	if ip == "" {
		return 0, nil
	}
	n, err := s.kv.Incr(ctx, rlIPQRPrefix+ip+":"+strings.TrimSpace(qrToken), time.Minute)
	if err != nil {
		return 0, err
	}
	if int(n) > s.sessionCfg.IPQRLimit {
		return int(n), domain.ErrRateLimitedPublic
	}
	return int(n), nil
}

// countSession limits the sessions of one sticker over all addresses. Above the
// limit only those are refused that have sent much themselves, so nobody can
// lock a sticker for the people who stand in front of it.
func (s *Issues) countSession(ctx context.Context, ip, qrToken string, share int) error {
	if ip = strings.TrimSpace(ip); ip != "" {
		if _, err := s.kv.Incr(ctx, busyIPPrefix+ip, time.Hour); err != nil {
			return err
		}
	}
	n, err := s.kv.Incr(ctx, rlQRPrefix+strings.TrimSpace(qrToken), time.Minute)
	if err != nil {
		return err
	}
	if int(n) > s.sessionCfg.QRGlobalLimit && share > ownShare {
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
