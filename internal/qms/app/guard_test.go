package app_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/kv"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/adapter/sessionkv"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

// guarded is the public page of one company, on a clock that the test sets.
type guarded struct {
	t      *testing.T
	svc    *app.Issues
	store  *memIssues
	outbox *memOutbox
	site   *app.ScannedSite
	ready  *domain.ReadyIssue
	clock  *fakeClock
}

func newGuarded(t *testing.T, caps app.ReportCaps, limits app.SessionConfig) *guarded {
	g := &guarded{t: t, store: &memIssues{}, outbox: &memOutbox{}, clock: newFakeClock(),
		ready: &domain.ReadyIssue{ID: uuid.New(), Item: "ac_unit", Name: "Not cooling", NameAR: "لا يبرد", Severity: domain.SeverityHigh},
		site: &app.ScannedSite{
			TenantID: uuid.New(), Active: true, Reportable: true, AccessMode: "active", PlaceCode: "ARF-IRQ-C01-T001/AC-01",
			Path: scope.Path{SectorID: uuid.New(), RegionID: uuid.New(), CampID: uuid.New(), TentID: uuid.New()},
		}}
	g.scan()
	g.svc = app.NewIssues(&memTx{}, g.store, nil, &fixedStaff{}, nil, g.outbox, nil, g.clock.Now).
		EnableHardenedPublic(&fixedScan{site: g.site}, sessionkv.Bridge{Store: kv.NewMemory(g.clock.Now)}, bypassBot{}, &memTempUploads{key: "k.jpg"}, fixedReady{g.ready}, limits).
		WithReportCaps(caps)
	return g
}

// scan moves on to another sticker.
func (g *guarded) scan() { g.site.LabelID = uuid.New() }

func (g *guarded) send(id uuid.UUID) (*domain.Issue, error) {
	sess, err := g.svc.OpenReportSession(context.Background(), "tok", "", "", "1.1.1.1")
	if err != nil {
		g.t.Fatal(err)
	}
	return g.svc.CreateFromQR(context.Background(), "tok", app.CreateFromQRCommand{ID: id, ReadyIssueID: g.ready.ID, SessionToken: sess.Token})
}

func roomy() app.SessionConfig { return app.SessionConfig{IPQRLimit: 1000, QRGlobalLimit: 1000} }

func TestTheSameProblemIsOneIssue(t *testing.T) {
	g := newGuarded(t, app.ReportCaps{}, roomy())
	ids := make([]uuid.UUID, 50)
	for n := range ids {
		ids[n] = uuid.New()
		if got, err := g.send(ids[n]); err != nil || got.ID != ids[n] {
			t.Fatalf("%v, %v", got, err)
		}
	}
	if len(g.store.byID) != 1 || g.store.byID[ids[0]].Reports != 50 || g.outbox.n != 1 {
		t.Fatalf("%d issues, %d reports, %d messages", len(g.store.byID), g.store.byID[ids[0]].Reports, g.outbox.n)
	}
	if _, err := g.send(ids[7]); !errors.Is(err, domain.ErrIssueExists) {
		t.Fatalf("the same report again gave %v", err)
	}

	// Taking one back, also that of whoever was first, leaves the others.
	for _, id := range ids[:49] {
		if err := g.svc.WithdrawFromQR(context.Background(), "tok", id, ""); err != nil {
			t.Fatal(err)
		}
	}
	if g.store.byID[ids[0]].Reports != 1 {
		t.Fatalf("%d reports left", g.store.byID[ids[0]].Reports)
	}
	if err := g.svc.WithdrawFromQR(context.Background(), "tok", ids[0], ""); !errors.Is(err, domain.ErrIssueNotFound) {
		t.Fatalf("taking one back twice gave %v", err)
	}
	if err := g.svc.WithdrawFromQR(context.Background(), "tok", ids[49], ""); err != nil || len(g.store.byID) != 0 {
		t.Fatalf("%v, %d issues left", err, len(g.store.byID))
	}

	// Work that was sent in did not help when somebody reports it again.
	first, _ := g.send(uuid.New())
	g.store.byID[first.ID].Status = domain.StatusResolved
	if _, err := g.send(uuid.New()); err != nil || len(g.store.byID) != 2 {
		t.Fatalf("%v, %d issues", err, len(g.store.byID))
	}
	// Another sticker is another thing.
	g.scan()
	if _, err := g.send(uuid.New()); err != nil || len(g.store.byID) != 3 {
		t.Fatalf("%v, %d issues", err, len(g.store.byID))
	}
}

func TestAboveTheCapReportsWaitApart(t *testing.T) {
	g := newGuarded(t, app.ReportCaps{Camp: 3, Company: 5}, roomy())
	send := func() *domain.Issue {
		g.scan()
		i, err := g.send(uuid.New())
		if err != nil {
			t.Fatal(err)
		}
		return i
	}
	for range 3 {
		if i := send(); i.Status != domain.StatusOpen {
			t.Fatal(i.Status)
		}
	}
	held := send()
	if held.Status != domain.StatusSuspicious || g.outbox.n != 3 {
		t.Fatalf("%s, %d messages", held.Status, g.outbox.n)
	}
	g.ready.Severity = domain.SeverityCritical
	if i := send(); i.Status != domain.StatusOpen {
		t.Fatalf("a critical report is %s", i.Status)
	}
	g.ready.Severity = domain.SeverityHigh

	// Other camps go on until the company has too many.
	g.site.Path.CampID = uuid.New()
	if a, b, c := send(), send(), send(); a.Status != domain.StatusOpen || b.Status != domain.StatusOpen || c.Status != domain.StatusSuspicious {
		t.Fatal(a.Status, b.Status, c.Status)
	}

	gpm := authz.With(context.Background(), authz.NewPrincipal(uuid.New(), g.site.TenantID, uuid.New(), []authz.Grant{{
		RoleID: uuid.New(), Level: domain.LevelGPM, Kind: scope.Company, Permissions: []authz.Permission{authz.QMSIssueManage},
	}}))
	before := g.outbox.n
	if n, err := g.svc.Screen(gpm, []uuid.UUID{held.ID, held.ID, uuid.New()}, true); err != nil || n != 1 || g.store.byID[held.ID].Status != domain.StatusOpen || g.outbox.n != before+1 {
		t.Fatalf("%d decided, %v, %s", n, err, g.store.byID[held.ID].Status)
	}
	// An hour later all is calm again.
	g.clock.Advance(61 * time.Minute)
	if i := send(); i.Status != domain.StatusOpen {
		t.Fatal(i.Status)
	}
	if n, err := g.svc.Screen(gpm, []uuid.UUID{held.ID}, false); err != nil || n != 0 {
		t.Fatalf("an open issue: %d decided, %v", n, err)
	}
}

func TestNobodyLocksAStickerForOthers(t *testing.T) {
	g := newGuarded(t, app.ReportCaps{}, app.SessionConfig{IPQRLimit: 40, QRGlobalLimit: 30})
	ctx, refused := context.Background(), 0
	for range 500 {
		if _, err := g.svc.OpenReportSession(ctx, "tok", "", "", "6.6.6.6"); errors.Is(err, domain.ErrRateLimitedPublic) {
			refused++
		}
		_, _ = g.svc.CreateFromQR(ctx, "tok", app.CreateFromQRCommand{SessionToken: "none", ClientIP: "6.6.6.7"})
		_, _ = g.svc.PresignFromQRSession(ctx, "tok", "none", "image/jpeg", 1, "6.6.6.8")
	}
	if refused < 460 {
		t.Fatalf("only %d of 500 refused", refused)
	}
	if _, err := g.send(uuid.New()); err != nil {
		t.Fatal(err)
	}
}

func TestASessionGetsTheLinksOfOneReport(t *testing.T) {
	g := newGuarded(t, app.ReportCaps{}, roomy())
	sess, err := g.svc.OpenReportSession(context.Background(), "tok", "", "", "1.1.1.1")
	if err != nil {
		t.Fatal(err)
	}
	link := func(kind string, size int64) error {
		_, err := g.svc.PresignFromQRSession(context.Background(), "tok", sess.Token, kind, size, "1.1.1.1")
		return err
	}
	for _, x := range []struct {
		kind string
		size int64
		want error
	}{
		{"image/jpeg", 0, domain.ErrIssueInvalid}, {"image/jpeg", domain.PublicMaxPhotoBytes + 1, domain.ErrPhotoTooLarge}, {"video/mp4", 100 << 20, domain.ErrPhotoTooLarge},
		{"image/jpeg", 1, nil}, {"image/jpeg", 1, nil}, {"image/jpeg", domain.PublicMaxPhotoBytes, nil}, {"image/png", 1, domain.ErrTooManyUploads},
		{"video/mp4", domain.PublicMaxVideoBytes, nil}, {"video/webm", 1, domain.ErrTooManyUploads},
	} {
		if err := link(x.kind, x.size); !errors.Is(err, x.want) {
			t.Errorf("%s of %d bytes: %v, want %v", x.kind, x.size, err, x.want)
		}
	}
}
