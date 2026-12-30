package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/audit"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/tenantctx"
)

type (
	passwordUsers interface {
		// LockByID loads the user for update, or returns
		// domain.ErrUserNotFound.
		LockByID(ctx context.Context, id uuid.UUID) (*domain.User, error)
		LockByIdentifier(ctx context.Context, id domain.Identifier) (*domain.User, error)
		Update(ctx context.Context, u *domain.User) error
	}
	resetStore interface {
		Insert(ctx context.Context, r *domain.PasswordReset) error
		// LockByHash loads the reset for update, or returns
		// domain.ErrInvalidResetToken.
		LockByHash(ctx context.Context, hash domain.TokenHash) (*domain.PasswordReset, error)
		Update(ctx context.Context, r *domain.PasswordReset) error
		// CountSince returns how many resets the user has asked for since then.
		CountSince(ctx context.Context, userID uuid.UUID, since time.Time) (int, error)
		// Supersede makes every open reset of the user worthless and removes
		// those from before the given time.
		Supersede(ctx context.Context, userID uuid.UUID, now, keepSince time.Time) error
	}
)

// ChangePasswordCommand is submitted by a signed-in user.
type ChangePasswordCommand struct {
	CurrentPassword string
	NewPassword     string
}

// ChangePassword lets a signed-in user choose a new password. It is also how
// a user created by someone else replaces the temporary password.
type ChangePassword struct {
	tx       Transactor
	users    passwordUsers
	sessions sessionRevoker
	hasher   PasswordHasher
	log      audit.Recorder
	policy   Policy
	now      func() time.Time
}

func NewChangePassword(tx Transactor, users passwordUsers, sessions sessionRevoker, hasher PasswordHasher,
	log audit.Recorder, policy Policy, now func() time.Time) *ChangePassword {
	return &ChangePassword{tx: tx, users: users, sessions: sessions, hasher: hasher, log: log, policy: policy, now: now}
}

// Execute changes the password and signs the user out everywhere else.
func (uc *ChangePassword) Execute(ctx context.Context, cmd ChangePasswordCommand) error {
	principal, err := currentPrincipal(ctx)
	if err != nil {
		return err
	}
	// A wrong current password is counted like a failed sign-in, so a stolen
	// access token cannot be used to guess the password without limit. The
	// count has to commit, hence `refused` instead of an error.
	var refused error
	err = uc.tx.WithinTenantTx(ctx, principal.TenantID, func(ctx context.Context) error {
		now := uc.now()
		user, err := uc.users.LockByID(ctx, principal.UserID)
		if err != nil {
			return err
		}
		if err := user.EnsureCanSignIn(now); err != nil {
			refused = domain.ErrCurrentPasswordIncorrect
			return nil
		}
		ok, err := uc.hasher.Verify(user.PasswordHash(), cmd.CurrentPassword)
		if err != nil {
			return fmt.Errorf("verify password: %w", err)
		}
		if !ok {
			locked := user.RecordFailedLogin(now, uc.policy.Lockout)
			if err := uc.users.Update(ctx, user); err != nil {
				return err
			}
			refused = domain.ErrCurrentPasswordIncorrect
			return uc.log.Record(ctx, audit.Entry{
				At: now, Actor: audit.User(user.ID()), Action: actionPasswordRejected,
				EntityType: entityUser, EntityID: user.ID(),
				Details: map[string]any{"reason": "wrong_current_password", "account_locked": locked},
			})
		}
		if cmd.NewPassword == cmd.CurrentPassword {
			return domain.ErrPasswordInvalid.WithFields(map[string]string{
				"new_password": "must differ from the current password",
			})
		}
		if err := setPassword(uc.hasher, user, cmd.NewPassword, now); err != nil {
			return err
		}
		if err := uc.users.Update(ctx, user); err != nil {
			return err
		}
		if err := uc.sessions.RevokeAllForUser(ctx, user.ID(), principal.SessionID, domain.RevokedPasswordChanged, now); err != nil {
			return err
		}
		return uc.log.Record(ctx, audit.Entry{
			At: now, Actor: audit.User(user.ID()), Action: actionPasswordChanged,
			EntityType: entityUser, EntityID: user.ID(),
		})
	})
	if err != nil {
		return err
	}
	return refused
}

// setPassword checks a user-chosen password against the policy and stores
// its hash on the user.
func setPassword(hasher PasswordHasher, user *domain.User, password string, now time.Time) error {
	if err := domain.CheckPassword(password, user.Email(), user.Phone()); err != nil {
		return err
	}
	hash, err := hasher.Hash(password)
	if err != nil {
		return fmt.Errorf("hash password: %w", err)
	}
	user.SetPassword(hash, now)
	return nil
}

// ResetNotice is what has to reach a user who asked to reset their password.
type ResetNotice struct {
	UserID     uuid.UUID
	TenantSlug string
	Company    string
	FullName   string
	// Locale is the language of the message, "ar" or anything else for
	// English.
	Locale string
	// Email and Phone are the user's contact points; either may be empty.
	Email string
	Phone string
	// Token is the secret to redeem. It must reach the user and nobody else.
	Token     string
	ExpiresAt time.Time
}

// PasswordResetSender delivers a reset token over a channel only the account
// owner can read.
type PasswordResetSender interface {
	SendPasswordReset(ctx context.Context, notice ResetNotice) error
	// SendPasswordChanged tells the owner of the account that a reset was
	// completed, so that they notice one they did not ask for. The notice
	// carries no token.
	SendPasswordChanged(ctx context.Context, notice ResetNotice) error
}

// maxResetsPerHour keeps strangers from filling somebody's inbox. Requests
// beyond it are ignored without a word, and the last message stays valid.
const maxResetsPerHour = 5

func resetNotice(tenant tenantctx.Tenant, user *domain.User, locale string) *ResetNotice {
	if locale == "" {
		locale = tenant.Locale
	}
	s := user.Snapshot()
	return &ResetNotice{UserID: s.ID, TenantSlug: tenant.Slug, Company: tenant.Name, FullName: s.FullName, Locale: locale, Email: s.Email, Phone: s.Phone}
}

// RequestPasswordReset starts a self-service password reset.
type RequestPasswordReset struct {
	tx     Transactor
	users  passwordUsers
	resets resetStore
	sender PasswordResetSender
	log    audit.Recorder
	policy Policy
	now    func() time.Time
}

func NewRequestPasswordReset(tx Transactor, users passwordUsers, resets resetStore, sender PasswordResetSender,
	log audit.Recorder, policy Policy, now func() time.Time) *RequestPasswordReset {
	return &RequestPasswordReset{tx: tx, users: users, resets: resets, sender: sender, log: log, policy: policy, now: now}
}

// RequestResetCommand names the account. Locale is the language the person
// was reading; empty stands for that of the company.
type RequestResetCommand struct {
	Identifier string
	Locale     string
}

// Execute succeeds whether or not the identifier belongs to an account that
// can be reset: the caller must not learn which identifiers exist.
func (uc *RequestPasswordReset) Execute(ctx context.Context, cmd RequestResetCommand) error {
	tenant, err := currentTenant(ctx)
	if err != nil {
		return err
	}
	identifier, err := domain.ParseIdentifier(cmd.Identifier)
	if err != nil {
		return nil
	}

	var notice *ResetNotice
	err = uc.tx.WithinTenantTx(ctx, tenant.ID, func(ctx context.Context) error {
		now := uc.now()
		user, err := uc.users.LockByIdentifier(ctx, identifier)
		if errors.Is(err, domain.ErrUserNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if user.Status() == domain.UserDisabled {
			return nil
		}
		asked, err := uc.resets.CountSince(ctx, user.ID(), now.Add(-time.Hour))
		if err != nil {
			return err
		}
		if asked >= maxResetsPerHour {
			return nil
		}

		id, err := newID()
		if err != nil {
			return err
		}
		token, err := newResetToken()
		if err != nil {
			return err
		}
		// Asking again invalidates what was sent before: only the newest
		// message works.
		if err := uc.resets.Supersede(ctx, user.ID(), now, now.Add(-24*time.Hour)); err != nil {
			return err
		}
		reset := domain.NewPasswordReset(id, tenant.ID, user.ID(), domain.HashResetToken(token), now, uc.policy.ResetTTL)
		if err := uc.resets.Insert(ctx, reset); err != nil {
			return err
		}
		notice = resetNotice(tenant, user, cmd.Locale)
		notice.Token, notice.ExpiresAt = token, reset.Snapshot().ExpiresAt
		return uc.log.Record(ctx, audit.Entry{
			At: now, Actor: audit.User(user.ID()), Action: actionResetRequested,
			EntityType: entityUser, EntityID: user.ID(),
		})
	})
	if err != nil || notice == nil {
		return err
	}
	// After commit: a message must never announce a token that was rolled
	// back.
	if err := uc.sender.SendPasswordReset(ctx, *notice); err != nil {
		return fmt.Errorf("send password reset: %w", err)
	}
	return nil
}

// ResetPasswordCommand redeems a reset token.
type ResetPasswordCommand struct {
	Token       string
	NewPassword string
	Locale      string
}

// ResetPassword completes a self-service password reset.
type ResetPassword struct {
	tx       Transactor
	users    passwordUsers
	resets   resetStore
	sessions sessionRevoker
	hasher   PasswordHasher
	sender   PasswordResetSender
	log      audit.Recorder
	now      func() time.Time
}

func NewResetPassword(tx Transactor, users passwordUsers, resets resetStore, sessions sessionRevoker,
	hasher PasswordHasher, sender PasswordResetSender, log audit.Recorder, now func() time.Time) *ResetPassword {
	return &ResetPassword{tx: tx, users: users, resets: resets, sessions: sessions, hasher: hasher, sender: sender, log: log, now: now}
}

// Execute sets the new password and ends every session of the user: whoever
// knew the old password is signed out.
func (uc *ResetPassword) Execute(ctx context.Context, cmd ResetPasswordCommand) error {
	tenant, err := currentTenant(ctx)
	if err != nil {
		return err
	}
	var notice *ResetNotice
	err = uc.tx.WithinTenantTx(ctx, tenant.ID, func(ctx context.Context) error {
		now := uc.now()
		reset, err := uc.resets.LockByHash(ctx, domain.HashResetToken(cmd.Token))
		if err != nil {
			return err
		}
		// If the new password is rejected below, the error rolls this
		// redemption back and the token stays good for another try.
		if err := reset.Redeem(now); err != nil {
			return err
		}
		user, err := uc.users.LockByID(ctx, reset.UserID())
		if err != nil {
			return err
		}
		if user.Status() == domain.UserDisabled {
			return domain.ErrInvalidResetToken
		}
		if err := setPassword(uc.hasher, user, cmd.NewPassword, now); err != nil {
			return err
		}
		if err := uc.users.Update(ctx, user); err != nil {
			return err
		}
		if err := uc.resets.Update(ctx, reset); err != nil {
			return err
		}
		if err := uc.sessions.RevokeAllForUser(ctx, user.ID(), uuid.Nil, domain.RevokedPasswordReset, now); err != nil {
			return err
		}
		notice = resetNotice(tenant, user, cmd.Locale)
		return uc.log.Record(ctx, audit.Entry{
			At: now, Actor: audit.User(user.ID()), Action: actionPasswordReset,
			EntityType: entityUser, EntityID: user.ID(),
		})
	})
	if err != nil {
		return err
	}
	// The password has been replaced, whatever becomes of the message.
	_ = uc.sender.SendPasswordChanged(ctx, *notice)
	return nil
}
