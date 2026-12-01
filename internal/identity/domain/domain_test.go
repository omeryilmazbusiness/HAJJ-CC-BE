package domain_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

var (
	t0       = time.Date(2026, 5, 20, 6, 0, 0, 0, time.UTC)
	tenantID = uuid.MustParse("0190a000-0000-7000-8000-000000000001")
)

func fieldsOf(t *testing.T, err error) map[string]string {
	t.Helper()
	e, ok := apperr.As(err)
	if !ok {
		t.Fatalf("got %v, want a classified error", err)
	}
	return e.Fields
}

// --- identifiers -------------------------------------------------------------

func TestNormalizeEmail(t *testing.T) {
	valid := map[string]string{
		"aisha@example.com":          "aisha@example.com",
		"  Aisha.Admin@Example.COM ": "aisha.admin@example.com",
		"a+tag@mail.example.co":      "a+tag@mail.example.co",
	}
	for raw, want := range valid {
		if got, err := domain.NormalizeEmail(raw); err != nil || got != want {
			t.Errorf("NormalizeEmail(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
	invalid := []string{"", "aisha", "aisha@", "@example.com", "aisha@example", "a b@example.com",
		"aisha@exa mple.com", `"quoted"@example.com`, "aisha@@example.com", strings.Repeat("a", 250) + "@example.com"}
	for _, raw := range invalid {
		if got, err := domain.NormalizeEmail(raw); err == nil {
			t.Errorf("NormalizeEmail(%q) = %q, want an error", raw, got)
		}
	}
}

func TestNormalizePhone(t *testing.T) {
	valid := map[string]string{
		"+966501234567":       "+966501234567",
		" +966 50 123-45.67 ": "+966501234567",
		"00966501234567":      "+966501234567",
		"+90 (532) 123 45 67": "+905321234567",
	}
	for raw, want := range valid {
		if got, err := domain.NormalizePhone(raw); err != nil || got != want {
			t.Errorf("NormalizePhone(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
	// A number without its country code is not unique, so it is refused.
	for _, raw := range []string{"", "0501234567", "501234567", "+0501234567", "+12345", "+1234567890123456", "+9665o1234567"} {
		if got, err := domain.NormalizePhone(raw); err == nil {
			t.Errorf("NormalizePhone(%q) = %q, want an error", raw, got)
		}
	}
}

func TestParseIdentifier(t *testing.T) {
	if id, err := domain.ParseIdentifier(" Aisha@Example.com "); err != nil || id != (domain.Identifier{Email: "aisha@example.com"}) {
		t.Errorf("e-mail: got %+v, %v", id, err)
	}
	if id, err := domain.ParseIdentifier("+966 50 123 4567"); err != nil || id != (domain.Identifier{Phone: "+966501234567"}) {
		t.Errorf("phone: got %+v, %v", id, err)
	}
	for _, raw := range []string{"", "aisha", "not@valid", "12345"} {
		if id, err := domain.ParseIdentifier(raw); err == nil {
			t.Errorf("ParseIdentifier(%q) = %+v, want an error", raw, id)
		}
	}
}

// --- password policy ----------------------------------------------------------

func TestCheckPassword(t *testing.T) {
	accepted := []string{
		"correct horse battery",        // length is what matters, not symbols
		"tenletters",                   // exactly the minimum
		strings.Repeat("x", 127) + "y", // exactly the maximum
		"şifre-çok-güçlü",              // counted in characters, not bytes
		"كلمة سر طويلة",                // any script
		"aisha is not my name",         // personal fragments shorter than the account's are fine
		"AnotherDecentPassword",
	}
	for _, password := range accepted {
		if err := domain.CheckPassword(password, "omer@example.com", "+966501234567"); err != nil {
			t.Errorf("CheckPassword(%q) = %v, want it accepted", password, err)
		}
	}

	rejected := map[string]string{
		"short":                    "too short",
		"ninechars":                "one below the minimum",
		strings.Repeat("x", 129):   "one above the maximum",
		"password123":              "common",
		"PASSWORD123":              "common whatever the casing",
		"1234567890":               "common",
		"my-omer.yilmaz-pass":      "contains the e-mail's local part",
		"call966501234567now":      "contains the phone number",
		"bad\xffbytes-in-password": "not valid text",
	}
	for password, why := range rejected {
		err := domain.CheckPassword(password, "Omer.Yilmaz@example.com", "+966501234567")
		if !errors.Is(err, domain.ErrPasswordInvalid) {
			t.Errorf("CheckPassword(%q) = %v, want ErrPasswordInvalid (%s)", password, err, why)
			continue
		}
		if fieldsOf(t, err)["new_password"] == "" {
			t.Errorf("CheckPassword(%q): the error does not say what is wrong with new_password", password)
		}
	}
}

// --- users -------------------------------------------------------------------

func newUser(t *testing.T) *domain.User {
	t.Helper()
	user, err := domain.NewUser(domain.NewUserParams{
		ID: uuid.Must(uuid.NewV7()), TenantID: tenantID,
		Email: " Aisha@Example.com ", Phone: "00966501234567", FullName: "  Aisha Admin ",
		PasswordHash: "hash-of-temporary", Now: t0,
	})
	if err != nil {
		t.Fatalf("NewUser: %v", err)
	}
	return user
}

func TestNewUser(t *testing.T) {
	s := newUser(t).Snapshot()
	if s.Email != "aisha@example.com" || s.Phone != "+966501234567" || s.FullName != "Aisha Admin" {
		t.Errorf("input was not normalised: %+v", s)
	}
	// Someone else created the account: it is not the user's own yet.
	if s.Status != domain.UserInvited || !s.MustChangePassword || s.ScopeVersion != 1 {
		t.Errorf("a new user must be invited and due a password change: %+v", s)
	}

	t.Run("one identifier is enough", func(t *testing.T) {
		for _, p := range []domain.NewUserParams{{Email: "a@example.com"}, {Phone: "+966501234567"}} {
			p.ID, p.TenantID, p.FullName, p.PasswordHash, p.Now = uuid.New(), tenantID, "Field Staff", "h", t0
			if _, err := domain.NewUser(p); err != nil {
				t.Errorf("NewUser(%+v): %v", p, err)
			}
		}
	})

	t.Run("every invalid field is reported", func(t *testing.T) {
		_, err := domain.NewUser(domain.NewUserParams{
			ID: uuid.New(), TenantID: tenantID, Email: "nope", Phone: "123", FullName: "x", PasswordHash: "h", Now: t0,
		})
		if !errors.Is(err, domain.ErrUserInvalid) {
			t.Fatalf("got %v, want ErrUserInvalid", err)
		}
		fields := fieldsOf(t, err)
		for _, name := range []string{"email", "phone", "full_name"} {
			if fields[name] == "" {
				t.Errorf("no error reported for %q: %v", name, fields)
			}
		}
	})

	t.Run("a user nobody can reach is refused", func(t *testing.T) {
		_, err := domain.NewUser(domain.NewUserParams{
			ID: uuid.New(), TenantID: tenantID, FullName: "No Contact", PasswordHash: "h", Now: t0,
		})
		if !errors.Is(err, domain.ErrUserInvalid) || fieldsOf(t, err)["email"] == "" {
			t.Errorf("got %v, want ErrUserInvalid on email", err)
		}
	})

	t.Run("missing ids are a programming error, not a validation error", func(t *testing.T) {
		_, err := domain.NewUser(domain.NewUserParams{Email: "a@example.com", FullName: "Aisha"})
		if _, classified := apperr.As(err); err == nil || classified {
			t.Errorf("got %v, want an unclassified error", err)
		}
	})
}

func TestUserLockout(t *testing.T) {
	policy := domain.LockoutPolicy{MaxFailedLogins: 3, LockDuration: 15 * time.Minute}
	user := newUser(t)

	for attempt := 1; attempt <= 2; attempt++ {
		if user.RecordFailedLogin(t0, policy) {
			t.Fatalf("locked after %d failed sign-ins, want 3", attempt)
		}
	}
	if err := user.EnsureCanSignIn(t0); err != nil {
		t.Fatalf("refused before the limit: %v", err)
	}
	if !user.RecordFailedLogin(t0, policy) {
		t.Fatal("the third failed sign-in did not lock the account")
	}

	if err := user.EnsureCanSignIn(t0.Add(policy.LockDuration - time.Second)); !errors.Is(err, domain.ErrUserLocked) {
		t.Errorf("during the lock: got %v, want ErrUserLocked", err)
	}
	afterLock := t0.Add(policy.LockDuration)
	if err := user.EnsureCanSignIn(afterLock); err != nil {
		t.Errorf("at the end of the lock: %v", err)
	}

	// The count restarted with the lock: the attacker gets a full round of
	// guesses per lock period, not one guess per period.
	if user.RecordFailedLogin(afterLock, policy) {
		t.Error("a single failure after a lock locked the account again")
	}

	user.RecordLogin(afterLock)
	if s := user.Snapshot(); s.FailedLogins != 0 || !s.LockedUntil.IsZero() || !s.LastLoginAt.Equal(afterLock) {
		t.Errorf("a successful sign-in must clear failures: %+v", s)
	}
}

func TestUserLockoutCanBeDisabled(t *testing.T) {
	user := newUser(t)
	for range 100 {
		if user.RecordFailedLogin(t0, domain.LockoutPolicy{}) {
			t.Fatal("locked although the policy sets no limit")
		}
	}
}

func TestDisabledUserCannotSignIn(t *testing.T) {
	s := newUser(t).Snapshot()
	s.Status = domain.UserDisabled
	if err := domain.RehydrateUser(s).EnsureCanSignIn(t0); !errors.Is(err, domain.ErrUserDisabled) {
		t.Errorf("got %v, want ErrUserDisabled", err)
	}
}

func TestSetPasswordActivatesInvitedUser(t *testing.T) {
	policy := domain.LockoutPolicy{MaxFailedLogins: 1, LockDuration: time.Hour}
	user := newUser(t)
	user.RecordFailedLogin(t0, policy)

	later := t0.Add(time.Minute)
	user.SetPassword("hash-of-own-password", later)

	s := user.Snapshot()
	if s.Status != domain.UserActive || s.MustChangePassword || s.PasswordHash != "hash-of-own-password" {
		t.Errorf("choosing a password must activate the account: %+v", s)
	}
	if !s.PasswordChangedAt.Equal(later) || !s.LockedUntil.IsZero() || s.FailedLogins != 0 {
		t.Errorf("choosing a password must record when and lift a lock: %+v", s)
	}
	// What authorizes the user is unchanged, so their tokens stay valid.
	if s.ScopeVersion != 1 {
		t.Errorf("scope version = %d, want it untouched by a password change", s.ScopeVersion)
	}
}

func TestUserRoundTrip(t *testing.T) {
	user := newUser(t)
	user.RecordFailedLogin(t0, domain.LockoutPolicy{MaxFailedLogins: 1, LockDuration: time.Hour})
	if got := domain.RehydrateUser(user.Snapshot()).Snapshot(); got != user.Snapshot() {
		t.Errorf("rehydrated %+v\nwant %+v", got, user.Snapshot())
	}
}

// --- sessions ----------------------------------------------------------------

var sessionPolicy = domain.SessionPolicy{TTL: 24 * time.Hour, RememberTTL: 30 * 24 * time.Hour, ReuseGrace: 30 * time.Second}

func hash(b byte) domain.TokenHash {
	var h domain.TokenHash
	h[0] = b
	return h
}

func newSession(remember bool) *domain.Session {
	return domain.NewSession(domain.NewSessionParams{
		ID: uuid.Must(uuid.NewV7()), TenantID: tenantID, UserID: uuid.New(),
		RefreshHash: hash(1), Remember: remember, DeviceName: "  Field tablet  ", Now: t0,
	}, sessionPolicy)
}

func TestRefreshTokenRoundTrip(t *testing.T) {
	token := domain.RefreshToken{SessionID: uuid.Must(uuid.NewV7())}
	for i := range token.Secret {
		token.Secret[i] = byte(i)
	}
	parsed, err := domain.ParseRefreshToken(token.String())
	if err != nil || parsed != token {
		t.Fatalf("ParseRefreshToken(String()) = %+v, %v", parsed, err)
	}
	if parsed.Hash() != token.Hash() || token.Hash().IsZero() {
		t.Error("the hash of a token must be stable and non-zero")
	}

	malformed := []string{
		"", "no-separator", token.SessionID.String(), token.SessionID.String() + ".", "not-a-uuid.AAAA",
		token.SessionID.String() + ".too-short",
		token.SessionID.String() + "." + strings.Repeat("A", 44), // 33 bytes
		token.String() + "=",
	}
	for _, raw := range malformed {
		if _, err := domain.ParseRefreshToken(raw); !errors.Is(err, domain.ErrInvalidRefreshToken) {
			t.Errorf("ParseRefreshToken(%q) = %v, want ErrInvalidRefreshToken", raw, err)
		}
	}
}

func TestSessionLifetime(t *testing.T) {
	short, long := newSession(false), newSession(true)
	if got := short.ExpiresAt().Sub(t0); got != sessionPolicy.TTL {
		t.Errorf("session lives %v, want %v", got, sessionPolicy.TTL)
	}
	if got := long.ExpiresAt().Sub(t0); got != sessionPolicy.RememberTTL {
		t.Errorf("remembered session lives %v, want %v", got, sessionPolicy.RememberTTL)
	}
	if !short.Active(t0.Add(sessionPolicy.TTL-time.Second)) || short.Active(t0.Add(sessionPolicy.TTL)) {
		t.Error("a session must be active until, and not at, its expiry")
	}
	if got := short.Snapshot().DeviceName; got != "Field tablet" {
		t.Errorf("device name = %q, want it trimmed", got)
	}
}

func TestSessionRotation(t *testing.T) {
	session := newSession(false)
	later := t0.Add(time.Hour)

	if err := session.Rotate(hash(1), hash(2), later, sessionPolicy); err != nil {
		t.Fatalf("rotate with the current token: %v", err)
	}
	s := session.Snapshot()
	if s.RefreshHash != hash(2) || s.PrevRefreshHash != hash(1) || !s.RotatedAt.Equal(later) {
		t.Errorf("rotation did not move the tokens along: %+v", s)
	}
	// Using a session keeps it alive: the lifetime is measured from last use.
	if got := s.ExpiresAt.Sub(later); got != sessionPolicy.TTL {
		t.Errorf("after rotation the session lives %v more, want %v", got, sessionPolicy.TTL)
	}
}

// On a bad connection the response to a refresh is lost; the client retries
// with the token it still has. That must work, and must not look like theft.
func TestSessionRotationToleratesALostResponse(t *testing.T) {
	session := newSession(false)
	if err := session.Rotate(hash(1), hash(2), t0, sessionPolicy); err != nil {
		t.Fatal(err)
	}

	retry := t0.Add(sessionPolicy.ReuseGrace)
	if err := session.Rotate(hash(1), hash(3), retry, sessionPolicy); err != nil {
		t.Fatalf("retry within the grace period: %v", err)
	}
	s := session.Snapshot()
	if s.RefreshHash != hash(3) || s.PrevRefreshHash != hash(1) {
		t.Errorf("the retry must replace the lost successor: %+v", s)
	}
	// Retries do not stretch the grace period.
	if !s.RotatedAt.Equal(t0) {
		t.Errorf("rotated_at moved to %v on a retry, want %v", s.RotatedAt, t0)
	}
	// The successor that was lost is dead now: it was replaced.
	if err := session.Rotate(hash(2), hash(4), retry, sessionPolicy); !errors.Is(err, domain.ErrRefreshTokenReused) {
		t.Errorf("the replaced successor: got %v, want ErrRefreshTokenReused", err)
	}
}

func TestSessionRotationDetectsReuse(t *testing.T) {
	tests := []struct {
		name      string
		presented domain.TokenHash
		after     time.Duration
	}{
		{"the previous token after the grace period", hash(1), sessionPolicy.ReuseGrace + time.Second},
		{"a token from further back", hash(9), time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			session := newSession(false)
			if err := session.Rotate(hash(1), hash(2), t0, sessionPolicy); err != nil {
				t.Fatal(err)
			}
			at := t0.Add(tt.after)
			if err := session.Rotate(tt.presented, hash(3), at, sessionPolicy); !errors.Is(err, domain.ErrRefreshTokenReused) {
				t.Fatalf("got %v, want ErrRefreshTokenReused", err)
			}
			// The thief and the owner are both signed out: nobody can tell
			// which of them holds the current token.
			s := session.Snapshot()
			if session.Active(at) || s.RevokeReason != domain.RevokedReuseDetected || s.RefreshHash != hash(2) {
				t.Errorf("reuse must revoke the session and issue nothing: %+v", s)
			}
			if err := session.Rotate(hash(2), hash(4), at, sessionPolicy); !errors.Is(err, domain.ErrInvalidRefreshToken) {
				t.Errorf("the current token after reuse: got %v, want ErrInvalidRefreshToken", err)
			}
		})
	}
}

// Before the first rotation there is no previous token, and an all-zero hash
// must not match that absence.
func TestSessionRotationRejectsZeroHashBeforeFirstRotation(t *testing.T) {
	session := newSession(false)
	if err := session.Rotate(domain.TokenHash{}, hash(2), t0, sessionPolicy); !errors.Is(err, domain.ErrRefreshTokenReused) {
		t.Errorf("got %v, want ErrRefreshTokenReused", err)
	}
}

func TestEndedSessionCannotRotate(t *testing.T) {
	expired := newSession(false)
	if err := expired.Rotate(hash(1), hash(2), t0.Add(sessionPolicy.TTL), sessionPolicy); !errors.Is(err, domain.ErrInvalidRefreshToken) {
		t.Errorf("expired session: got %v, want ErrInvalidRefreshToken", err)
	}

	revoked := newSession(false)
	revoked.Revoke(domain.RevokedLogout, t0)
	if err := revoked.Rotate(hash(1), hash(2), t0, sessionPolicy); !errors.Is(err, domain.ErrInvalidRefreshToken) {
		t.Errorf("revoked session: got %v, want ErrInvalidRefreshToken", err)
	}
	// The first reason is the true one.
	revoked.Revoke(domain.RevokedPasswordChanged, t0.Add(time.Hour))
	if s := revoked.Snapshot(); s.RevokeReason != domain.RevokedLogout || !s.RevokedAt.Equal(t0) {
		t.Errorf("revoking twice changed the record: %+v", s)
	}
}

func TestSessionRoundTrip(t *testing.T) {
	session := newSession(true)
	_ = session.Rotate(hash(1), hash(2), t0.Add(time.Minute), sessionPolicy)
	session.Revoke(domain.RevokedLogoutAll, t0.Add(time.Hour))
	if got := domain.RehydrateSession(session.Snapshot()).Snapshot(); got != session.Snapshot() {
		t.Errorf("rehydrated %+v\nwant %+v", got, session.Snapshot())
	}
}

func TestPasswordReset(t *testing.T) {
	const ttl = 30 * time.Minute
	newReset := func() *domain.PasswordReset {
		return domain.NewPasswordReset(uuid.New(), tenantID, uuid.New(), domain.HashResetToken("secret"), t0, ttl)
	}

	reset := newReset()
	if err := reset.Redeem(t0.Add(ttl - time.Second)); err != nil {
		t.Fatalf("redeem in time: %v", err)
	}
	if err := reset.Redeem(t0.Add(time.Minute)); !errors.Is(err, domain.ErrInvalidResetToken) {
		t.Errorf("second use: got %v, want ErrInvalidResetToken", err)
	}
	if err := newReset().Redeem(t0.Add(ttl)); !errors.Is(err, domain.ErrInvalidResetToken) {
		t.Errorf("at expiry: got %v, want ErrInvalidResetToken", err)
	}
	if domain.HashResetToken("secret") == domain.HashResetToken("Secret") {
		t.Error("different tokens hash alike")
	}
	if got := domain.RehydratePasswordReset(reset.Snapshot()).Snapshot(); got != reset.Snapshot() {
		t.Errorf("rehydrated %+v\nwant %+v", got, reset.Snapshot())
	}
}

// --- roles -------------------------------------------------------------------

func attrs(name string, level int, scope string) domain.RoleAttributes {
	return domain.RoleAttributes{Name: name, Description: "A role.", Level: level, ScopeType: scope}
}

func newRole(t *testing.T, level int, permissions ...string) *domain.Role {
	t.Helper()
	role, err := domain.NewRole(uuid.Must(uuid.NewV7()), tenantID, attrs("Shift Lead", level, "camp"), permissions, t0)
	if err != nil {
		t.Fatalf("NewRole: %v", err)
	}
	return role
}

func TestNewRole(t *testing.T) {
	role := newRole(t, 42, "task.create", "checklist.submit", "task.create")
	s := role.Snapshot()
	if s.Name != "Shift Lead" || s.Level != 42 || s.ScopeType != domain.ScopeCamp || s.FullAccess {
		t.Errorf("unexpected role: %+v", s)
	}
	want := []authz.Permission{authz.ChecklistSubmit, authz.TaskCreate}
	if !slices.Equal(s.Permissions, want) {
		t.Errorf("permissions = %v, want them sorted and without duplicates: %v", s.Permissions, want)
	}

	_, err := domain.NewRole(uuid.New(), tenantID,
		domain.RoleAttributes{Name: "x", Description: strings.Repeat("d", 501), Level: 0, ScopeType: "galaxy"},
		[]string{"task.create", "task.destroy", "root"}, t0)
	if !errors.Is(err, domain.ErrRoleInvalid) {
		t.Fatalf("got %v, want ErrRoleInvalid", err)
	}
	fields := fieldsOf(t, err)
	for _, name := range []string{"name", "description", "level", "scope_type", "permissions"} {
		if fields[name] == "" {
			t.Errorf("no error reported for %q: %v", name, fields)
		}
	}
	if !strings.Contains(fields["permissions"], "task.destroy") || !strings.Contains(fields["permissions"], "root") {
		t.Errorf("the unknown permissions are not named: %q", fields["permissions"])
	}
}

// Level 0 belongs to the administrator role; a custom role cannot claim it.
func TestCustomRoleLevelBounds(t *testing.T) {
	for level, ok := range map[int]bool{-1: false, 0: false, 1: true, 999: true, 1000: false} {
		_, err := domain.NewRole(uuid.New(), tenantID, attrs("Bounded", level, "company"), nil, t0)
		if (err == nil) != ok {
			t.Errorf("level %d: err = %v, want accepted = %t", level, err, ok)
		}
	}
}

func TestRoleUpdate(t *testing.T) {
	role := newRole(t, 42, "task.create")
	later := t0.Add(time.Hour)

	if err := role.Update(attrs("  Night Shift Lead ", 41, "region"), later); err != nil {
		t.Fatalf("Update: %v", err)
	}
	s := role.Snapshot()
	if s.Name != "Night Shift Lead" || s.Level != 41 || s.ScopeType != domain.ScopeRegion || !s.UpdatedAt.Equal(later) {
		t.Errorf("update not applied: %+v", s)
	}
	if !slices.Equal(s.Permissions, []authz.Permission{authz.TaskCreate}) || !s.CreatedAt.Equal(t0) {
		t.Errorf("update touched what it must not: %+v", s)
	}

	// A refused update leaves the role exactly as it was.
	err := role.Update(attrs("", 5000, "camp"), later.Add(time.Hour))
	if !errors.Is(err, domain.ErrRoleInvalid) || len(fieldsOf(t, err)) != 2 {
		t.Errorf("got %v, want ErrRoleInvalid naming two fields", err)
	}
	if got := role.Snapshot(); got.Name != s.Name || got.Level != s.Level || !got.UpdatedAt.Equal(s.UpdatedAt) {
		t.Errorf("a refused update changed the role: %+v", got)
	}
}

func TestSetPermissionsReportsTheDifference(t *testing.T) {
	role := newRole(t, 42, "task.create", "task.assign")

	added, removed, err := role.SetPermissions([]string{"task.assign", "checklist.submit", "qms.issue.create"}, t0)
	if err != nil {
		t.Fatalf("SetPermissions: %v", err)
	}
	if !slices.Equal(added, []authz.Permission{authz.ChecklistSubmit, authz.QMSIssueCreate}) {
		t.Errorf("added = %v", added)
	}
	if !slices.Equal(removed, []authz.Permission{authz.TaskCreate}) {
		t.Errorf("removed = %v", removed)
	}

	added, removed, err = role.SetPermissions([]string{"qms.issue.create", "task.assign", "checklist.submit"}, t0)
	if err != nil || len(added) != 0 || len(removed) != 0 {
		t.Errorf("same set in another order: added %v, removed %v, err %v; want no change", added, removed, err)
	}

	if _, _, err := role.SetPermissions([]string{"task.assign", "nope"}, t0); !errors.Is(err, domain.ErrRoleInvalid) {
		t.Errorf("unknown permission: got %v, want ErrRoleInvalid", err)
	}
	if got := role.Permissions(); len(got) != 3 {
		t.Errorf("a refused change altered the permissions: %v", got)
	}

	if _, _, err := role.SetPermissions(nil, t0); err != nil || len(role.Permissions()) != 0 {
		t.Errorf("a role may hold no permissions at all: %v, %v", role.Permissions(), err)
	}
}

func TestAdminRoleIsProtected(t *testing.T) {
	admin := domain.NewAdminRole(uuid.New(), tenantID, "Company Admin", "Administers the account.", t0)
	if !admin.FullAccess() || admin.Level() != domain.AdminLevel || admin.ScopeType() != domain.ScopeCompany {
		t.Fatalf("unexpected administrator role: %+v", admin.Snapshot())
	}

	// It holds everything by definition, so there is nothing to edit.
	if _, _, err := admin.SetPermissions([]string{"task.create"}, t0); !errors.Is(err, domain.ErrRoleProtected) {
		t.Errorf("SetPermissions: got %v, want ErrRoleProtected", err)
	}
	for _, a := range []domain.RoleAttributes{attrs("Demoted", 5, "company"), attrs("Moved", 0, "camp")} {
		if err := admin.Update(a, t0); !errors.Is(err, domain.ErrRoleProtected) {
			t.Errorf("Update(%+v): got %v, want ErrRoleProtected", a, err)
		}
	}
	// A tenant may still call it what it likes.
	if err := admin.Update(attrs("Şirket Yöneticisi", 0, "company"), t0); err != nil {
		t.Errorf("rename: %v", err)
	}
	if s := admin.Snapshot(); s.Name != "Şirket Yöneticisi" || !s.FullAccess || s.Level != 0 {
		t.Errorf("after rename: %+v", s)
	}
}

// companyWide is a principal holding one role on the whole company.
func companyWide(level int, perms ...authz.Permission) authz.Principal {
	return authz.NewPrincipal(uuid.New(), uuid.New(), uuid.New(), []authz.Grant{
		{RoleID: uuid.New(), Level: level, Kind: scope.Company, Permissions: perms},
	})
}

func administrator() authz.Principal {
	return authz.NewPrincipal(uuid.New(), uuid.New(), uuid.New(), []authz.Grant{
		{RoleID: uuid.New(), Level: domain.AdminLevel, FullAccess: true, Kind: scope.Company},
	})
}

// on is a principal holding one role on a node of the tree.
func on(level int, kind scope.Kind, path scope.Path, perms ...authz.Permission) authz.Principal {
	return authz.NewPrincipal(uuid.New(), uuid.New(), uuid.New(), []authz.Grant{
		{RoleID: uuid.New(), Level: level, Kind: kind, Path: path, Permissions: perms},
	})
}

func TestRoleRankGuard(t *testing.T) {
	role := newRole(t, 30)
	tests := []struct {
		name  string
		actor authz.Principal
		want  error
	}{
		{"a senior actor", companyWide(10, authz.RoleManage), nil},
		{"a peer", companyWide(30, authz.RoleManage), nil},
		{"a junior actor", companyWide(40, authz.RoleManage), domain.ErrRoleOutranksActor},
		{"an administrator", administrator(), nil},
		{"an actor without any role", authz.NewPrincipal(uuid.New(), uuid.New(), uuid.New(), nil), scope.ErrOutOfScope},
		// A role is the whole company's definition. Managing roles in one
		// camp would be managing them everywhere.
		{"a senior actor who manages roles in one camp only",
			on(10, scope.Camp, scope.Path{SectorID: uuid.New(), RegionID: uuid.New(), CampID: uuid.New()}, authz.RoleManage),
			scope.ErrOutOfScope},
		{"a company-wide actor without the permission", companyWide(10, authz.TaskCreate), scope.ErrOutOfScope},
	}
	for _, tt := range tests {
		if err := role.EnsureManageableBy(tt.actor); !errors.Is(err, tt.want) {
			t.Errorf("%s: got %v, want %v", tt.name, err, tt.want)
		}
	}
}

func TestGrantGuard(t *testing.T) {
	actor := companyWide(10, authz.TaskCreate, authz.RoleManage)

	if err := domain.EnsureGrantable(actor, []authz.Permission{authz.TaskCreate}); err != nil {
		t.Errorf("granting a held permission: %v", err)
	}
	if err := domain.EnsureGrantable(actor, nil); err != nil {
		t.Errorf("granting nothing: %v", err)
	}
	err := domain.EnsureGrantable(actor, []authz.Permission{authz.TaskCreate, authz.AnnouncementPublish, authz.TaskAssign})
	if !errors.Is(err, domain.ErrPermissionNotHeld) {
		t.Fatalf("got %v, want ErrPermissionNotHeld", err)
	}
	detail := fieldsOf(t, err)["permissions"]
	if !strings.Contains(detail, "announcement.publish") || !strings.Contains(detail, "task.assign") || strings.Contains(detail, "task.create") {
		t.Errorf("the error must name exactly what is missing: %q", detail)
	}

	// Held in one camp is not held everywhere a role may be given.
	camp := scope.Path{SectorID: uuid.New(), RegionID: uuid.New(), CampID: uuid.New()}
	local := authz.NewPrincipal(uuid.New(), uuid.New(), uuid.New(), []authz.Grant{
		{RoleID: uuid.New(), Level: 10, Kind: scope.Company, Permissions: []authz.Permission{authz.RoleManage}},
		{RoleID: uuid.New(), Level: 40, Kind: scope.Camp, Path: camp, Permissions: []authz.Permission{authz.TaskCreate}},
	})
	if err := domain.EnsureGrantable(local, []authz.Permission{authz.TaskCreate}); !errors.Is(err, domain.ErrPermissionNotHeld) {
		t.Errorf("a permission held in one camp was put into a role: %v", err)
	}

	var all []authz.Permission
	for _, info := range authz.Catalog() {
		all = append(all, info.Code)
	}
	if err := domain.EnsureGrantable(administrator(), all); err != nil {
		t.Errorf("an administrator may grant everything: %v", err)
	}
}

func TestRoleRoundTrip(t *testing.T) {
	role := newRole(t, 42, "task.create", "checklist.submit")
	got, want := domain.RehydrateRole(role.Snapshot()).Snapshot(), role.Snapshot()
	if !slices.Equal(got.Permissions, want.Permissions) {
		t.Errorf("permissions %v, want %v", got.Permissions, want.Permissions)
	}
	got.Permissions, want.Permissions = nil, nil
	if !equalRole(got, want) {
		t.Errorf("rehydrated %+v\nwant %+v", got, want)
	}
}

func equalRole(a, b domain.RoleSnapshot) bool {
	return a.ID == b.ID && a.TenantID == b.TenantID && a.Name == b.Name && a.Description == b.Description &&
		a.Level == b.Level && a.ScopeType == b.ScopeType && a.FullAccess == b.FullAccess &&
		a.CreatedAt.Equal(b.CreatedAt) && a.UpdatedAt.Equal(b.UpdatedAt)
}

func TestDefaultRoles(t *testing.T) {
	templates := domain.DefaultRoles()

	names := map[string]bool{}
	admins := 0
	previous := -1
	for _, tpl := range templates {
		role := domain.NewRoleFromTemplate(uuid.New(), tenantID, tpl, t0)
		s := role.Snapshot()

		if names[strings.ToLower(s.Name)] {
			t.Errorf("default role name %q is not unique", s.Name)
		}
		names[strings.ToLower(s.Name)] = true
		if s.Level <= previous {
			t.Errorf("%s: level %d does not follow %d; the defaults must be listed from senior to junior", s.Name, s.Level, previous)
		}
		previous = s.Level

		if s.FullAccess {
			admins++
			continue
		}
		// Each default must be a role the tenant could have created itself.
		codes := make([]string, len(s.Permissions))
		for i, p := range s.Permissions {
			codes[i] = string(p)
		}
		if _, err := domain.NewRole(uuid.New(), tenantID, attrs(s.Name, s.Level, string(s.ScopeType)), codes, t0); err != nil {
			t.Errorf("%s: the default role is not a valid role: %v", s.Name, err)
		}
		if !slices.IsSorted(s.Permissions) {
			t.Errorf("%s: permissions are not sorted: %v", s.Name, s.Permissions)
		}
	}
	if admins != 1 {
		t.Errorf("%d administrator roles among the defaults, want exactly 1", admins)
	}
	for _, name := range []string{"company admin", "gpm", "sector gm", "region supervisor", "field test engineer", "camp manager", "amir", "qms inspector", "contractor admin"} {
		if !names[name] {
			t.Errorf("the default role set lacks %q", name)
		}
	}
}

// A template's permission slice is shared by several roles; building one role
// must not disturb the next.
func TestDefaultRolesDoNotShareState(t *testing.T) {
	first := domain.DefaultRoles()
	for _, tpl := range first {
		domain.NewRoleFromTemplate(uuid.New(), tenantID, tpl, t0)
	}
	second := domain.DefaultRoles()
	for i := range first {
		if !slices.Equal(first[i].Permissions, second[i].Permissions) {
			t.Errorf("%s: permissions changed between calls: %v then %v", first[i].Name, first[i].Permissions, second[i].Permissions)
		}
	}
}
