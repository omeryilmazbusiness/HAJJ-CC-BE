// Package domain holds the identity rules: who a user is, how a session
// stays alive and what a role may grant.
package domain

import (
	"errors"
	"time"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
)

var (
	// ErrInvalidCredentials is the one answer to every failed sign-in. An
	// unknown identifier, a wrong password, a locked and a disabled account
	// are indistinguishable from outside, so that sign-in cannot be used to
	// find out who has an account.
	ErrInvalidCredentials  = apperr.Unauthenticated("invalid_credentials", "The identifier or password is incorrect.")
	ErrInvalidRefreshToken = apperr.Unauthenticated("invalid_refresh_token", "The refresh token is invalid or has expired.")
	// ErrInvalidAccessToken does not say what was wrong with the token: a
	// malformed, expired and revoked token all look the same.
	ErrInvalidAccessToken = apperr.Unauthenticated("invalid_token", "Missing or invalid bearer token.")
	// ErrTokenStale tells a client that its roles or scope changed: it must
	// refresh its token and reload what it cached about the user.
	ErrTokenStale             = apperr.Unauthenticated("token_stale", "Your access has changed. Refresh the token.")
	ErrPasswordChangeRequired = apperr.Forbidden("password_change_required", "Change your password to continue.")

	ErrUserNotFound    = apperr.NotFound("user_not_found", "User not found.")
	ErrUserInvalid     = apperr.Invalid("user_invalid", "User data is invalid.")
	ErrIdentifierTaken = apperr.Conflict("user_identifier_taken", "A user with this e-mail address or phone number already exists.")

	ErrPasswordInvalid          = apperr.Invalid("password_invalid", "The password does not meet the requirements.")
	ErrCurrentPasswordIncorrect = apperr.Invalid("current_password_incorrect", "The current password is incorrect.")
	ErrInvalidResetToken        = apperr.Invalid("invalid_reset_token", "The reset token is invalid or has expired.")

	ErrRoleNotFound      = apperr.NotFound("role_not_found", "Role not found.")
	ErrRoleInvalid       = apperr.Invalid("role_invalid", "Role data is invalid.")
	ErrRoleNameTaken     = apperr.Conflict("role_name_taken", "A role with this name already exists.")
	ErrRoleInUse         = apperr.Conflict("role_in_use", "The role is assigned to users.")
	ErrRoleProtected     = apperr.Conflict("role_protected", "The administrator role cannot be changed this way.")
	ErrRoleOutranksActor = apperr.Forbidden("role_outranks_actor", "You cannot manage a role senior to your own.")
	ErrPermissionNotHeld = apperr.Forbidden("permission_not_held", "You cannot grant a permission you do not hold.")

	ErrAssignmentInvalid  = apperr.Invalid("assignment_invalid", "The role assignment is invalid.")
	ErrAssignmentNotFound = apperr.NotFound("assignment_not_found", "The user does not hold this role assignment.")
	ErrAssignmentExists   = apperr.Conflict("assignment_exists", "The user already holds this role there.")
	// ErrRoleNotJunior keeps delegation pointing downwards: nobody can make
	// a peer, let alone a superior.
	ErrRoleNotJunior = apperr.Forbidden("role_not_junior", "You can only give roles junior to your own.")
	// ErrUserNotManageable protects accounts the actor does not fully
	// outrank: someone who also works elsewhere, or at the same level.
	ErrUserNotManageable = apperr.Forbidden("user_not_manageable",
		"You can only manage users who are junior to you everywhere they work.")
	ErrCannotManageSelf = apperr.Forbidden("cannot_manage_self", "You cannot change your own account this way.")
	// ErrLastAdmin keeps a company from locking itself out.
	ErrLastAdmin = apperr.Conflict("last_admin", "The company must keep at least one active administrator.")
)

// ErrScopeNotFound is returned by the directory of organization nodes for an
// id that names no node of the asked kind. Clients see it as an invalid
// assignment.
var ErrScopeNotFound = errors.New("identity: no such organization node")

// Reasons a known account is refused at sign-in. They are for the audit log;
// clients only ever see ErrInvalidCredentials.
var (
	ErrUserDisabled = errors.New("identity: user is disabled")
	ErrUserLocked   = errors.New("identity: user is locked after failed sign-ins")
)

// storable normalises a timestamp to what PostgreSQL stores (UTC, microsecond
// precision) so that an aggregate equals itself after a round trip. The zero
// time stays zero: it means "never".
func storable(t time.Time) time.Time {
	if t.IsZero() {
		return time.Time{}
	}
	return t.UTC().Truncate(time.Microsecond)
}
