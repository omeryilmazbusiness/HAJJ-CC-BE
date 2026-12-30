package domain

import (
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

// UserStatus is the lifecycle state of an account.
type UserStatus string

const (
	// UserInvited accounts were created for someone who has not yet signed
	// in and chosen a password of their own.
	UserInvited UserStatus = "invited"
	UserActive  UserStatus = "active"
	// UserDisabled accounts keep their history but cannot sign in.
	UserDisabled UserStatus = "disabled"
)

const (
	minFullNameLength = 2
	maxFullNameLength = 120
)

// LockoutPolicy slows password guessing against a single account.
type LockoutPolicy struct {
	// MaxFailedLogins consecutive failures lock the account.
	MaxFailedLogins int
	LockDuration    time.Duration
}

// User is an account of one tenant. Fields are unexported so that every
// change goes through a method that keeps the invariants.
type User struct {
	id                 uuid.UUID
	tenantID           uuid.UUID
	email              string // "" when the user has none
	phone              string // "" when the user has none
	fullName           string
	photoKey           string // "" when the user has no photo
	status             UserStatus
	passwordHash       string
	mustChangePassword bool
	failedLogins       int
	lockedUntil        time.Time // zero when not locked
	scopeVersion       int64
	passwordChangedAt  time.Time // zero until the user chooses a password
	lastLoginAt        time.Time // zero until the first sign-in
	createdAt          time.Time
	updatedAt          time.Time
}

// NewUserParams is the raw input for NewUser.
type NewUserParams struct {
	ID       uuid.UUID
	TenantID uuid.UUID
	Email    string
	Phone    string
	FullName string
	// PasswordHash is the hash of a temporary password: the account is
	// created by someone else, who must not end up knowing the real one.
	PasswordHash string
	Now          time.Time
}

// NewUser validates p and returns an invited user who has to choose a
// password at the first sign-in. All invalid fields are reported together.
func NewUser(p NewUserParams) (*User, error) {
	if p.ID == uuid.Nil || p.TenantID == uuid.Nil || p.PasswordHash == "" {
		return nil, errors.New("identity: user id, tenant id and password hash are required")
	}
	now := storable(p.Now)
	user := &User{
		id:                 p.ID,
		tenantID:           p.TenantID,
		status:             UserInvited,
		passwordHash:       p.PasswordHash,
		mustChangePassword: true,
		scopeVersion:       1,
		createdAt:          now,
		updatedAt:          now,
	}
	if fields := user.applyProfile(Profile{Email: p.Email, Phone: p.Phone, FullName: p.FullName}); len(fields) > 0 {
		return nil, ErrUserInvalid.WithFields(fields)
	}
	return user, nil
}

// Profile is what identifies a person: their name and how they sign in.
type Profile struct {
	Email    string
	Phone    string
	FullName string
}

// UpdateProfile replaces the name and the identifiers. All invalid fields
// are reported together.
func (u *User) UpdateProfile(p Profile, now time.Time) error {
	changed := *u
	if fields := changed.applyProfile(p); len(fields) > 0 {
		return ErrUserInvalid.WithFields(fields)
	}
	changed.updatedAt = storable(now)
	*u = changed
	return nil
}

// ReplacePhoto keeps where the photo of the user stands, "" for none, and
// returns where the one before it stood.
func (u *User) ReplacePhoto(key string, now time.Time) (previous string) {
	previous, u.photoKey, u.updatedAt = u.photoKey, key, storable(now)
	return previous
}

// applyProfile validates p and, if it is valid, stores it. It returns the
// invalid fields keyed by their API name.
func (u *User) applyProfile(p Profile) map[string]string {
	fields := map[string]string{}

	var email, phone string
	var err error
	if strings.TrimSpace(p.Email) != "" {
		if email, err = NormalizeEmail(p.Email); err != nil {
			fields["email"] = err.Error()
		}
	}
	if strings.TrimSpace(p.Phone) != "" {
		if phone, err = NormalizePhone(p.Phone); err != nil {
			fields["phone"] = err.Error()
		}
	}
	if strings.TrimSpace(p.Email) == "" && strings.TrimSpace(p.Phone) == "" {
		fields["email"] = "an e-mail address or a phone number is required"
	}
	fullName := strings.TrimSpace(p.FullName)
	if n := utf8.RuneCountInString(fullName); n < minFullNameLength || n > maxFullNameLength {
		fields["full_name"] = "must be between 2 and 120 characters"
	}
	if len(fields) == 0 {
		u.email, u.phone, u.fullName = email, phone, fullName
	}
	return fields
}

func (u *User) ID() uuid.UUID            { return u.id }
func (u *User) TenantID() uuid.UUID      { return u.tenantID }
func (u *User) Email() string            { return u.email }
func (u *User) Phone() string            { return u.phone }
func (u *User) PasswordHash() string     { return u.passwordHash }
func (u *User) MustChangePassword() bool { return u.mustChangePassword }
func (u *User) ScopeVersion() int64      { return u.scopeVersion }
func (u *User) Status() UserStatus       { return u.status }

// EnsureCanSignIn reports why the account must be refused, or nil.
func (u *User) EnsureCanSignIn(now time.Time) error {
	switch {
	case u.status == UserDisabled:
		return ErrUserDisabled
	case now.Before(u.lockedUntil):
		return ErrUserLocked
	}
	return nil
}

// RecordFailedLogin counts a wrong password and reports whether this attempt
// locked the account. The count restarts with each lock, so every lock costs
// the attacker a full LockDuration for MaxFailedLogins guesses.
func (u *User) RecordFailedLogin(now time.Time, policy LockoutPolicy) (locked bool) {
	u.failedLogins++
	u.updatedAt = storable(now)
	if policy.MaxFailedLogins > 0 && u.failedLogins >= policy.MaxFailedLogins {
		u.failedLogins = 0
		u.lockedUntil = storable(now.Add(policy.LockDuration))
		return true
	}
	return false
}

// RecordLogin notes a successful sign-in and forgets earlier failures.
func (u *User) RecordLogin(now time.Time) {
	u.failedLogins = 0
	u.lockedUntil = time.Time{}
	u.lastLoginAt = storable(now)
	u.updatedAt = u.lastLoginAt
}

// SetPassword stores a password the user chose. It is what turns an invited
// account into an active one.
func (u *User) SetPassword(hash string, now time.Time) {
	u.passwordHash = hash
	u.mustChangePassword = false
	u.failedLogins = 0
	u.lockedUntil = time.Time{}
	if u.status == UserInvited {
		u.status = UserActive
	}
	u.passwordChangedAt = storable(now)
	u.updatedAt = u.passwordChangedAt
}

// SetTemporaryPassword stores a password someone else chose for the user,
// who has to replace it at the next sign-in. It also lifts a lock: whoever
// resets a password has decided that the person may try again.
func (u *User) SetTemporaryPassword(hash string, now time.Time) {
	u.passwordHash = hash
	u.mustChangePassword = true
	u.failedLogins = 0
	u.lockedUntil = time.Time{}
	u.updatedAt = storable(now)
}

// Disable keeps the account and its history but ends its use. It reports
// whether anything changed.
func (u *User) Disable(now time.Time) bool {
	if u.status == UserDisabled {
		return false
	}
	u.status = UserDisabled
	u.updatedAt = storable(now)
	return true
}

// Enable puts a disabled account back where it was: active if its user
// ever chose a password, invited otherwise. It reports whether anything
// changed.
func (u *User) Enable(now time.Time) bool {
	if u.status != UserDisabled {
		return false
	}
	u.status = UserInvited
	if !u.passwordChangedAt.IsZero() {
		u.status = UserActive
	}
	u.updatedAt = storable(now)
	return true
}

// UserSnapshot is the plain-data form of a User, for persistence and DTOs.
type UserSnapshot struct {
	ID                 uuid.UUID
	TenantID           uuid.UUID
	Email              string
	Phone              string
	FullName           string
	PhotoKey           string
	Status             UserStatus
	PasswordHash       string
	MustChangePassword bool
	FailedLogins       int
	LockedUntil        time.Time
	ScopeVersion       int64
	PasswordChangedAt  time.Time
	LastLoginAt        time.Time
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

func (u *User) Snapshot() UserSnapshot {
	return UserSnapshot{
		ID:                 u.id,
		TenantID:           u.tenantID,
		Email:              u.email,
		Phone:              u.phone,
		FullName:           u.fullName,
		PhotoKey:           u.photoKey,
		Status:             u.status,
		PasswordHash:       u.passwordHash,
		MustChangePassword: u.mustChangePassword,
		FailedLogins:       u.failedLogins,
		LockedUntil:        u.lockedUntil,
		ScopeVersion:       u.scopeVersion,
		PasswordChangedAt:  u.passwordChangedAt,
		LastLoginAt:        u.lastLoginAt,
		CreatedAt:          u.createdAt,
		UpdatedAt:          u.updatedAt,
	}
}

// RehydrateUser rebuilds a User from stored state. It does not validate.
func RehydrateUser(s UserSnapshot) *User {
	return &User{
		id:                 s.ID,
		tenantID:           s.TenantID,
		email:              s.Email,
		phone:              s.Phone,
		fullName:           s.FullName,
		photoKey:           s.PhotoKey,
		status:             s.Status,
		passwordHash:       s.PasswordHash,
		mustChangePassword: s.MustChangePassword,
		failedLogins:       s.FailedLogins,
		lockedUntil:        storable(s.LockedUntil),
		scopeVersion:       s.ScopeVersion,
		passwordChangedAt:  storable(s.PasswordChangedAt),
		lastLoginAt:        storable(s.LastLoginAt),
		createdAt:          storable(s.CreatedAt),
		updatedAt:          storable(s.UpdatedAt),
	}
}
