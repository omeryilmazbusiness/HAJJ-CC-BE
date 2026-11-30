package jwt_test

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"

	gojwt "github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	identityjwt "github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/adapter/jwt"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/app"
)

const ttl = 15 * time.Minute

var (
	key      = strings.Repeat("k", identityjwt.MinKeyLength)
	otherKey = strings.Repeat("o", identityjwt.MinKeyLength)
	now      = time.Date(2026, 5, 20, 6, 0, 0, 0, time.UTC)
	claims   = app.AccessClaims{
		UserID:       uuid.MustParse("0190a000-0000-7000-8000-000000000001"),
		TenantID:     uuid.MustParse("0190a000-0000-7000-8000-000000000002"),
		SessionID:    uuid.MustParse("0190a000-0000-7000-8000-000000000003"),
		ScopeVersion: 7,
	}
)

func newTokens(t *testing.T, signingKey, previousKey string) *identityjwt.Tokens {
	t.Helper()
	tokens, err := identityjwt.New(signingKey, previousKey, ttl)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return tokens
}

func issue(t *testing.T, tokens *identityjwt.Tokens) string {
	t.Helper()
	token, _, err := tokens.Issue(claims, now)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	return token
}

func TestIssueAndVerify(t *testing.T) {
	tokens := newTokens(t, key, "")
	token, expiresAt, err := tokens.Issue(claims, now)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	if !expiresAt.Equal(now.Add(ttl)) {
		t.Errorf("expires at %v, want %v", expiresAt, now.Add(ttl))
	}

	got, err := tokens.Verify(token, now.Add(ttl-time.Second))
	if err != nil || got != claims {
		t.Errorf("Verify = %+v, %v; want %+v", got, err, claims)
	}
	// Expiry is judged against the caller's clock, not the wall clock.
	if _, err := tokens.Verify(token, now.Add(ttl)); err == nil {
		t.Error("a token was accepted at its expiry")
	}
}

// The expiry a client is told is the one in the token: whole seconds, in
// UTC, whatever the server's clock and zone look like.
func TestReportedExpiryIsTheTokensOwn(t *testing.T) {
	tokens := newTokens(t, key, "")
	local := time.Date(2026, 5, 20, 9, 0, 0, 987_654_321, time.FixedZone("AST", 3*60*60))
	token, expiresAt, err := tokens.Issue(claims, local)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	if expiresAt.Location() != time.UTC || expiresAt.Nanosecond() != 0 {
		t.Errorf("reported expiry %v is not a whole second in UTC", expiresAt)
	}
	if _, err := tokens.Verify(token, expiresAt.Add(-time.Nanosecond)); err != nil {
		t.Errorf("the token is refused before its reported expiry: %v", err)
	}
	if _, err := tokens.Verify(token, expiresAt); err == nil {
		t.Error("the token outlives its reported expiry")
	}
}

// What a user may do is resolved on the server for every request. A token
// that listed roles, permissions or camps would go stale and grow without
// bound.
func TestTokenCarriesNoAuthorization(t *testing.T) {
	token := issue(t, newTokens(t, key, ""))
	payload, err := base64.RawURLEncoding.DecodeString(strings.Split(token, ".")[1])
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal(payload, &body); err != nil {
		t.Fatal(err)
	}
	allowed := map[string]bool{"iss": true, "sub": true, "iat": true, "exp": true, "tid": true, "sid": true, "sv": true}
	for name := range body {
		if !allowed[name] {
			t.Errorf("the token carries an unexpected claim %q", name)
		}
	}
	if len(body) != len(allowed) {
		t.Errorf("claims = %v, want exactly %v", body, allowed)
	}
}

func TestVerifyRejectsForgedAndForeignTokens(t *testing.T) {
	tokens := newTokens(t, key, "")
	valid := issue(t, tokens)
	parts := strings.Split(valid, ".")

	sign := func(method gojwt.SigningMethod, signingKey any, c gojwt.MapClaims) string {
		t.Helper()
		signed, err := gojwt.NewWithClaims(method, c).SignedString(signingKey)
		if err != nil {
			t.Fatalf("sign: %v", err)
		}
		return signed
	}
	good := func() gojwt.MapClaims {
		return gojwt.MapClaims{
			"iss": "hajj-cc", "sub": claims.UserID.String(), "tid": claims.TenantID.String(),
			"sid": claims.SessionID.String(), "sv": 7, "iat": now.Unix(), "exp": now.Add(ttl).Unix(),
		}
	}
	with := func(name string, value any) gojwt.MapClaims {
		c := good()
		if value == nil {
			delete(c, name)
		} else {
			c[name] = value
		}
		return c
	}

	// The algorithm "none" attack: an unsigned token that claims to need no
	// signature.
	unsigned := sign(gojwt.SigningMethodNone, gojwt.UnsafeAllowNoneSignatureType, good())

	forged := map[string]string{
		"empty":                 "",
		"garbage":               "not-a-token",
		"signed with other key": issue(t, newTokens(t, otherKey, "")),
		"tampered payload":      parts[0] + "." + base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"x"}`)) + "." + parts[2],
		"signature stripped":    parts[0] + "." + parts[1] + ".",
		"algorithm none":        unsigned,
		"stronger HMAC variant": sign(gojwt.SigningMethodHS512, []byte(key), good()),
		"another issuer":        sign(gojwt.SigningMethodHS256, []byte(key), with("iss", "someone-else")),
		"no expiry":             sign(gojwt.SigningMethodHS256, []byte(key), with("exp", nil)),
		"subject is not an id":  sign(gojwt.SigningMethodHS256, []byte(key), with("sub", "admin")),
		"tenant missing":        sign(gojwt.SigningMethodHS256, []byte(key), with("tid", nil)),
		"session is not an id":  sign(gojwt.SigningMethodHS256, []byte(key), with("sid", "1")),
	}
	for name, token := range forged {
		if got, err := tokens.Verify(token, now); err == nil {
			t.Errorf("%s: accepted as %+v", name, got)
		}
	}

	// The control: the same construction with nothing wrong is accepted, so
	// the cases above fail for the reason they name.
	if got, err := tokens.Verify(sign(gojwt.SigningMethodHS256, []byte(key), good()), now); err != nil || got != claims {
		t.Errorf("control token: %+v, %v", got, err)
	}
}

// Rotating the signing key must not sign every user out.
func TestKeyRotation(t *testing.T) {
	before := newTokens(t, key, "")
	old := issue(t, before)

	after := newTokens(t, otherKey, key)
	if got, err := after.Verify(old, now); err != nil || got != claims {
		t.Errorf("a token signed with the previous key: %+v, %v", got, err)
	}
	// New tokens are signed with the new key only.
	fresh := issue(t, after)
	if _, err := before.Verify(fresh, now); err == nil {
		t.Error("the new token verifies with the old key: it was not signed with the new one")
	}
	if _, err := after.Verify(fresh, now); err != nil {
		t.Errorf("a token signed with the current key: %v", err)
	}

	// Once the previous key is dropped, its tokens are dead.
	if _, err := newTokens(t, otherKey, "").Verify(old, now); err == nil {
		t.Error("a token of a retired key was accepted")
	}
}

func TestNewRejectsWeakConfiguration(t *testing.T) {
	short := strings.Repeat("k", identityjwt.MinKeyLength-1)
	for name, build := range map[string]func() (*identityjwt.Tokens, error){
		"short signing key":  func() (*identityjwt.Tokens, error) { return identityjwt.New(short, "", ttl) },
		"empty signing key":  func() (*identityjwt.Tokens, error) { return identityjwt.New("", "", ttl) },
		"short previous key": func() (*identityjwt.Tokens, error) { return identityjwt.New(key, short, ttl) },
		"zero lifetime":      func() (*identityjwt.Tokens, error) { return identityjwt.New(key, "", 0) },
		"negative lifetime":  func() (*identityjwt.Tokens, error) { return identityjwt.New(key, "", -time.Minute) },
	} {
		if _, err := build(); err == nil {
			t.Errorf("%s was accepted", name)
		} else if strings.Contains(err.Error(), short) {
			t.Errorf("%s: the error leaks the key", name)
		}
	}
}
