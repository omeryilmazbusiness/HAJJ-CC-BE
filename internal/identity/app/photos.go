package app

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/audit"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
)

// PhotoFiles keeps the profile photos themselves; a user only knows the key.
type PhotoFiles interface {
	// SaveUserPhoto checks the picture, makes the photo out of it and
	// returns the key it stands under.
	SaveUserPhoto(ctx context.Context, tenantID, userID uuid.UUID, picture []byte) (string, error)
	// DeleteUserPhoto is no error for a photo that is gone already.
	DeleteUserPhoto(ctx context.Context, tenantID uuid.UUID, key string) error
}

// Photos changes and removes profile photos: everyone their own, and whoever
// may change an account also the photo of it.
type Photos struct {
	staff
	files PhotoFiles
	warn  *slog.Logger
}

func NewPhotos(deps StaffDeps, files PhotoFiles, warn *slog.Logger) (*Photos, error) {
	s, err := newStaff(deps)
	if err != nil {
		return nil, err
	}
	if files == nil || warn == nil {
		return nil, errors.New("identity: profile photos need a place for the files and a log")
	}
	return &Photos{staff: s, files: files, warn: warn}, nil
}

// Set replaces the photo of a user: the caller's own, or that of someone whose
// account the caller may change.
func (uc *Photos) Set(ctx context.Context, userID uuid.UUID, picture []byte) (UserDetails, error) {
	actor, err := currentPrincipal(ctx)
	if err != nil {
		return UserDetails{}, err
	}
	// Asked before any work on the picture, and again when it is stored.
	err = uc.Tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		_, _, err := uc.changeable(ctx, actor, userID)
		return err
	})
	if err != nil {
		return UserDetails{}, err
	}
	key, err := uc.files.SaveUserPhoto(ctx, actor.TenantID, userID, picture)
	if err != nil {
		return UserDetails{}, err
	}
	var (
		out      UserDetails
		previous string
	)
	err = uc.Tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		user, held, err := uc.changeable(ctx, actor, userID)
		if err != nil {
			return err
		}
		now := uc.Now()
		previous = user.ReplacePhoto(key, now)
		if err := uc.Users.UpdatePhoto(ctx, user); err != nil {
			return err
		}
		out = details(actor, user, held)
		return uc.Log.Record(ctx, audit.Entry{
			At: now, Actor: audit.User(actor.UserID), Action: actionUserPhotoChanged, EntityType: entityUser, EntityID: userID,
		})
	})
	if err != nil {
		uc.discard(ctx, actor.TenantID, key)
		return UserDetails{}, err
	}
	if previous != "" {
		uc.discard(ctx, actor.TenantID, previous)
	}
	return out, nil
}

// Remove takes the photo of a user away, by the same rule as Set. Without a
// photo there is nothing to do.
func (uc *Photos) Remove(ctx context.Context, userID uuid.UUID) error {
	actor, err := currentPrincipal(ctx)
	if err != nil {
		return err
	}
	return uc.Tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		user, _, err := uc.changeable(ctx, actor, userID)
		if err != nil {
			return err
		}
		now := uc.Now()
		previous := user.ReplacePhoto("", now)
		if previous == "" {
			return nil
		}
		// The file goes first: "removed" must not be said while it is still
		// there. Should the rest fail, the request can simply be repeated.
		if err := uc.files.DeleteUserPhoto(ctx, actor.TenantID, previous); err != nil {
			return err
		}
		if err := uc.Users.UpdatePhoto(ctx, user); err != nil {
			return err
		}
		return uc.Log.Record(ctx, audit.Entry{
			At: now, Actor: audit.User(actor.UserID), Action: actionUserPhotoRemoved, EntityType: entityUser, EntityID: userID,
		})
	})
}

// changeable loads the user, locked, if the caller may change the photo.
func (uc *Photos) changeable(ctx context.Context, actor authz.Principal, userID uuid.UUID) (*domain.User, []RoleGrant, error) {
	if userID == actor.UserID {
		user, err := uc.Users.LockByID(ctx, userID)
		return user, nil, err
	}
	user, held, err := uc.subject(ctx, actor, userID)
	if err != nil {
		return nil, nil, err
	}
	return user, held, domain.EnsureManageable(actor, userID, held)
}

// discard deletes a photo that nobody points at any more. It is no reason to
// fail the request, which is done; the caller may even have left by now.
func (uc *Photos) discard(ctx context.Context, tenantID uuid.UUID, key string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := uc.files.DeleteUserPhoto(ctx, tenantID, key); err != nil {
		uc.warn.WarnContext(ctx, "a profile photo stays in the storage", slog.String("object_key", key), slog.String("error", err.Error()))
	}
}
