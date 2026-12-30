package app_test

import (
	"errors"
	"log/slog"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/identitytest"
)

func TestPhotos(t *testing.T) {
	o := newOrg(t)
	files := identitytest.NewPhotos()
	photos, err := app.NewPhotos(app.StaffDeps{
		Tx: o.store, Users: o.store.Users(), Roles: o.store.Roles(), Sessions: o.store.Sessions(), Resets: o.store.Resets(), Links: o.store.Links(),
		Directory: o.store.Directory(), Hasher: o.hasher, Log: o.store.Audit(), Now: o.clock.Now,
	}, files, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	kept := func(want string, a account) {
		t.Helper()
		if got := string(files.Files()[o.stored(a).PhotoKey]); got != want || (want != "" && len(files.Files()) != 1) {
			t.Fatalf("the photo is %q of %d files, want %q alone", got, len(files.Files()), want)
		}
	}
	mark := o.mark()

	// An amir staffs nobody, but the own photo is theirs.
	if _, err := photos.Set(o.ctx(o.amirA1), o.amirA1.id, []byte("own")); err != nil {
		t.Fatal(err)
	}
	kept("own", o.amirA1)
	// Whoever may change the account may change the photo; the old one goes.
	set, err := photos.Set(o.ctx(o.gpm), o.amirA1.id, []byte("second"))
	if err != nil || set.User.PhotoKey != o.stored(o.amirA1).PhotoKey {
		t.Fatalf("the GPM sets the photo: %+v, %v", set.User, err)
	}
	kept("second", o.amirA1)

	for name, c := range map[string]struct {
		by, of account
		want   error
	}{
		"of someone above":     {o.supervisor, o.gpm, domain.ErrUserNotFound},
		"of a peer":            {o.managerA, o.managerB, domain.ErrUserNotFound},
		"of nobody":            {o.gpm, account{id: uuid.New()}, domain.ErrUserNotFound},
		"by one without staff": {o.amirA1, o.managerA, domain.ErrUserNotFound},
	} {
		if _, err := photos.Set(o.ctx(c.by), c.of.id, []byte("x")); !errors.Is(err, c.want) {
			t.Errorf("setting a photo %s: %v", name, err)
		}
		if err := photos.Remove(o.ctx(c.by), c.of.id); !errors.Is(err, c.want) {
			t.Errorf("removing a photo %s: %v", name, err)
		}
	}
	kept("second", o.amirA1)

	// While the file cannot be deleted, nobody is told that it is gone.
	files.Err = errors.New("storage is down")
	if err := photos.Remove(o.ctx(o.amirA1), o.amirA1.id); !errors.Is(err, files.Err) {
		t.Fatalf("removing without a storage: %v", err)
	}
	files.Err = nil
	kept("second", o.amirA1)
	for range 2 { // the second time there is nothing left to do
		if err := photos.Remove(o.ctx(o.amirA1), o.amirA1.id); err != nil {
			t.Fatal(err)
		}
	}
	if len(files.Files()) != 0 || o.stored(o.amirA1).PhotoKey != "" {
		t.Error("the photo is still there")
	}
	if got := o.changes(mark); !slices.Equal(got, []string{"user.photo_changed", "user.photo_changed", "user.photo_removed"}) {
		t.Errorf("audited %v", got)
	}
}
