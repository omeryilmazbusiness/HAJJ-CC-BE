package app_test

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/domain"
)

// logoFiles keeps logos in memory and takes any picture as it is.
type logoFiles struct {
	files map[string]string
	err   error
}

func (f *logoFiles) SaveLogo(_ context.Context, _, _ uuid.UUID, picture []byte) (string, error) {
	key := uuid.NewString()
	f.files[key] = string(picture)
	return key, f.err
}

func (f *logoFiles) DeleteLogo(_ context.Context, _ uuid.UUID, key string) error {
	if f.err == nil {
		delete(f.files, key)
	}
	return f.err
}

func TestContractorLogos(t *testing.T) {
	w, files := newWorld(t), &logoFiles{files: map[string]string{}}
	contractors := app.NewContractors(w.store, w.store.Contractors(), w.store.Audit(), func() time.Time { return w.now }).
		WithLogos(files, slog.New(slog.DiscardHandler))
	firm, err := contractors.Create(w.admin, "CoolAir", "active")
	if err != nil {
		t.Fatal(err)
	}
	kept := func(want string) {
		t.Helper()
		c, err := contractors.Get(w.admin, firm.ID)
		if err != nil || files.files[c.LogoKey] != want || len(files.files) != min(1, len(want)) {
			t.Fatalf("kept %v under %+v, want %q alone (%v)", files.files, c, want, err)
		}
	}

	for _, picture := range []string{"first", "second"} {
		if _, err := contractors.SetLogo(w.admin, firm.ID, []byte(picture)); err != nil {
			t.Fatal(err)
		}
		kept(picture)
	}
	// Another name leaves the logo alone.
	if _, err := contractors.Update(w.admin, firm.ID, "CoolAir KSA", "inactive"); err != nil {
		t.Fatal(err)
	}
	kept("second")

	if _, err := contractors.SetLogo(w.minaGM, firm.ID, []byte("x")); !errors.Is(err, scope.ErrOutOfScope) {
		t.Errorf("a sector GM sets the logo: %v", err)
	}
	if err := contractors.RemoveLogo(w.minaGM, firm.ID); !errors.Is(err, scope.ErrOutOfScope) {
		t.Errorf("a sector GM removes the logo: %v", err)
	}
	if _, err := contractors.SetLogo(w.admin, uuid.New(), []byte("x")); !errors.Is(err, domain.ErrContractorNotFound) {
		t.Errorf("a logo of nobody: %v", err)
	}
	files.err = errors.New("storage is down")
	if err := contractors.RemoveLogo(w.admin, firm.ID); !errors.Is(err, files.err) {
		t.Errorf("removing without a storage: %v", err)
	}
	files.err = nil
	kept("second")

	for range 2 { // the second time there is nothing left to do
		if err := contractors.RemoveLogo(w.admin, firm.ID); err != nil {
			t.Fatal(err)
		}
		kept("")
	}
	var did []string
	for _, a := range w.store.Audit().Actions(w.tenant) {
		if strings.Contains(a, "logo") {
			did = append(did, a)
		}
	}
	if got := strings.Join(did, " "); got != "contractor.logo_changed contractor.logo_changed contractor.logo_removed" {
		t.Errorf("audited %q", got)
	}

	// The logo goes with the contractor.
	if _, err := contractors.SetLogo(w.admin, firm.ID, []byte("last")); err != nil {
		t.Fatal(err)
	}
	if err := contractors.Delete(w.admin, firm.ID); err != nil || len(files.files) != 0 {
		t.Errorf("after deleting the contractor %d files are left (%v)", len(files.files), err)
	}
}
