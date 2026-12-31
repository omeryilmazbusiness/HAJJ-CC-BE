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

func TestHardenedPublicSessionAndSubmit(t *testing.T) {
	tenant := uuid.New()
	campID, regionID, sectorID := uuid.New(), uuid.New(), uuid.New()
	tentID, labelID := uuid.New(), uuid.New()
	managerID, supervisorID := uuid.New(), uuid.New()
	sessionID := uuid.New()
	photoKey := "tenants/" + tenant.String() + "/media/temp/" + sessionID.String() + "/" + uuid.New().String() + ".jpg"

	store := &memIssues{}
	outbox := &memOutbox{}
	memKV := kv.NewMemory(time.Now)
	temps := &memTempUploads{key: photoKey, sessionID: sessionID}

	svc := app.NewIssues(&memTx{}, store, &fixedPlace{
		path: scope.Path{SectorID: sectorID, RegionID: regionID, CampID: campID, TentID: tentID},
		code: "ARF-IRQ-C01-T001",
	}, &fixedStaff{managers: []uuid.UUID{managerID}, supervisors: []uuid.UUID{supervisorID}},
		&memObjects{}, outbox, nil, time.Now).EnableHardenedPublic(&fixedScan{
		site: &app.ScannedSite{
			TenantID: tenant, LabelID: labelID, Active: true, Reportable: true, AccessMode: "active",
			Path:      scope.Path{SectorID: sectorID, RegionID: regionID, CampID: campID, TentID: tentID},
			PlaceCode: "ARF-IRQ-C01-T001",
		},
	}, sessionkv.Bridge{Store: memKV}, bypassBot{}, temps, nil, app.SessionConfig{IPQRLimit: 100, QRGlobalLimit: 100})

	// Force predictable session id via temps binding after OpenReportSession.
	sess, err := svc.OpenReportSession(context.Background(), "tok", "cf-ok", "", "1.2.3.4")
	if err != nil {
		t.Fatal(err)
	}
	temps.sessionID = sess.ID
	temps.key = "tenants/" + tenant.String() + "/media/temp/" + sess.ID.String() + "/" + uuid.New().String() + ".jpg"

	presign, err := svc.PresignFromQRSession(context.Background(), "tok", sess.Token, "image/jpeg", 1000, "1.2.3.4")
	if err != nil {
		t.Fatal(err)
	}
	if presign.ObjectKey == "" {
		t.Fatal("empty key")
	}

	issue, err := svc.CreateFromQR(context.Background(), "tok", app.CreateFromQRCommand{
		SessionToken: sess.Token, Description: "water leak near AC", ClientIP: "1.2.3.4",
		Photos: []app.PhotoInput{{ObjectKey: temps.key, ContentType: "image/jpeg"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if issue.Status != domain.StatusPendingVerification || issue.Source != domain.SourceQRPublic {
		t.Fatalf("%+v", issue)
	}
	if outbox.n != 0 {
		t.Fatalf("outbox must wait for verification, got %d", outbox.n)
	}
	if _, err := svc.CreateFromQR(context.Background(), "tok", app.CreateFromQRCommand{
		SessionToken: sess.Token, Description: "reuse", ClientIP: "1.2.3.4",
		Photos: []app.PhotoInput{{ObjectKey: temps.key, ContentType: "image/jpeg"}},
	}); err == nil {
		t.Fatal("session must be one-time")
	}
}

func TestReadyIssueIsOpenAtOnceAndCanBeTakenBack(t *testing.T) {
	ctx, clock := context.Background(), newFakeClock()
	site := &app.ScannedSite{
		TenantID: uuid.New(), LabelID: uuid.New(), Active: true, Reportable: true, AccessMode: "active",
		Path: scope.Path{SectorID: uuid.New(), RegionID: uuid.New(), CampID: uuid.New(), TentID: uuid.New()}, PlaceCode: "ARF-IRQ-C01-T001/AC-01",
	}
	ready := &domain.ReadyIssue{ID: uuid.New(), Item: "ac_unit", Name: "Not cooling", NameAR: "لا يبرد", Severity: domain.SeverityHigh}
	store, outbox := &memIssues{}, &memOutbox{}
	svc := app.NewIssues(&memTx{}, store, nil, &fixedStaff{}, nil, outbox, nil, clock.Now).
		EnableHardenedPublic(&fixedScan{site: site}, sessionkv.Bridge{Store: kv.NewMemory(clock.Now)}, bypassBot{}, nil, fixedReady{ready}, app.SessionConfig{IPQRLimit: 100, QRGlobalLimit: 100})
	send := func(cmd app.CreateFromQRCommand) (*domain.Issue, error) {
		sess, err := svc.OpenReportSession(ctx, "tok", "", "", "1.1.1.1")
		if err != nil {
			t.Fatal(err)
		}
		cmd.SessionToken = sess.Token
		return svc.CreateFromQR(ctx, "tok", cmd)
	}

	id := uuid.New()
	issue, err := send(app.CreateFromQRCommand{ID: id, ReadyIssueID: ready.ID, Severity: domain.SeverityLow})
	if err != nil {
		t.Fatal(err)
	}
	if issue.ID != id || issue.Status != domain.StatusOpen || issue.Title != ready.Name || issue.TitleAR != ready.NameAR ||
		issue.Item != ready.Item || issue.Severity != ready.Severity || issue.Classification != domain.ClassManual || outbox.n != 1 {
		t.Fatalf("%+v, %d events", issue, outbox.n)
	}
	if _, err := send(app.CreateFromQRCommand{ReadyIssueID: uuid.New()}); !errors.Is(err, domain.ErrReadyIssueNotFound) {
		t.Fatalf("an unknown ready issue gave %v", err)
	}
	if _, err := send(app.CreateFromQRCommand{Description: "no photo"}); !errors.Is(err, domain.ErrPhotoRequired) {
		t.Fatalf("a report without a photo gave %v", err)
	}

	clock.Advance(domain.WithdrawWithin + time.Second)
	if err := svc.WithdrawFromQR(ctx, "tok", id, "1.1.1.1"); !errors.Is(err, domain.ErrTransition) {
		t.Fatalf("taking it back too late gave %v", err)
	}
	clock.Advance(-domain.WithdrawWithin)
	own := site.LabelID
	site.LabelID = uuid.New()
	if err := svc.WithdrawFromQR(ctx, "tok", id, "1.1.1.1"); !errors.Is(err, domain.ErrIssueNotFound) {
		t.Fatalf("taking it back with another sticker gave %v", err)
	}
	site.LabelID = own
	if err := svc.WithdrawFromQR(ctx, "tok", id, "1.1.1.1"); err != nil || len(store.byID) != 0 {
		t.Fatalf("%v, %d left", err, len(store.byID))
	}
}

// fixedReady holds one ready issue.
type fixedReady struct{ one *domain.ReadyIssue }

func (f fixedReady) FindByID(_ context.Context, id uuid.UUID) (*domain.ReadyIssue, error) {
	if id != f.one.ID {
		return nil, domain.ErrReadyIssueNotFound
	}
	return f.one, nil
}
func (f fixedReady) LockByID(ctx context.Context, id uuid.UUID) (*domain.ReadyIssue, error) {
	return f.FindByID(ctx, id)
}
func (f fixedReady) List(context.Context, string, uuid.UUID, int) ([]*domain.ReadyIssue, error) {
	return []*domain.ReadyIssue{f.one}, nil
}
func (fixedReady) Insert(context.Context, *domain.ReadyIssue) error { return nil }
func (fixedReady) Update(context.Context, *domain.ReadyIssue) error { return nil }
func (fixedReady) Delete(context.Context, uuid.UUID) error          { return nil }

func TestStrictRequiresCode(t *testing.T) {
	svc := app.NewIssues(&memTx{}, &memIssues{}, &fixedPlace{}, &fixedStaff{}, nil, nil, nil, time.Now).
		EnableHardenedPublic(&fixedScan{site: &app.ScannedSite{
			TenantID: uuid.New(), LabelID: uuid.New(), Active: true, Reportable: true,
			AccessMode: "strict", StrictCode: "GATE-7",
		}}, sessionkv.Bridge{Store: kv.NewMemory(time.Now)}, bypassBot{}, &memTempUploads{}, nil, app.SessionConfig{IPQRLimit: 100, QRGlobalLimit: 100})
	if _, err := svc.OpenReportSession(context.Background(), "tok", "cf", "", "1.1.1.1"); err == nil {
		t.Fatal("expected strict failure")
	}
	if _, err := svc.OpenReportSession(context.Background(), "tok", "cf", "GATE-7", "1.1.1.1"); err != nil {
		t.Fatal(err)
	}
}

func TestCreateRoutesToManagerAndSupervisor(t *testing.T) {
	tenant := uuid.New()
	campID, regionID, sectorID := uuid.New(), uuid.New(), uuid.New()
	tentID := uuid.New()
	managerID, supervisorID := uuid.New(), uuid.New()
	reporter := authz.NewPrincipal(uuid.New(), tenant, uuid.New(), []authz.Grant{{
		RoleID: uuid.New(), Level: 50, Kind: scope.Tent,
		Path:        scope.Path{SectorID: sectorID, RegionID: regionID, CampID: campID, TentID: tentID},
		Permissions: []authz.Permission{authz.QMSIssueCreate},
	}})
	ctx := authz.With(context.Background(), reporter)

	store := &memIssues{}
	svc := app.NewIssues(&memTx{}, store, &fixedPlace{
		path: scope.Path{SectorID: sectorID, RegionID: regionID, CampID: campID, TentID: tentID},
		code: "ARF-IRQ-C01-T001",
	}, &fixedStaff{managers: []uuid.UUID{managerID}, supervisors: []uuid.UUID{supervisorID}},
		nil, &memOutbox{}, nil, time.Now)

	id := uuid.New()
	issue, err := svc.Create(ctx, app.CreateCommand{
		ID: id, Title: "AC broken", Severity: domain.SeverityHigh,
		ScopeKind: scope.Tent, ScopeID: tentID,
		Photos: []app.PhotoInput{{ObjectKey: "tenants/" + tenant.String() + "/media/photos/x.jpg", ContentType: "image/jpeg"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if issue.ID != id || issue.Status != domain.StatusOpen || issue.PlaceCode != "ARF-IRQ-C01-T001" {
		t.Fatalf("%+v", issue)
	}
	kinds := map[string]uuid.UUID{}
	for _, r := range issue.Recipients {
		kinds[r.Kind] = r.UserID
	}
	if kinds[domain.RecipientManager] != managerID || kinds[domain.RecipientSupervisor] != supervisorID {
		t.Fatalf("recipients %+v", issue.Recipients)
	}
}

type memTx struct{}

func (memTx) WithinTenantTx(ctx context.Context, _ uuid.UUID, fn func(context.Context) error) error {
	return fn(ctx)
}

type fixedPlace struct {
	path scope.Path
	code string
}

func (f *fixedPlace) Locate(context.Context, scope.Kind, uuid.UUID) (scope.Path, error) {
	return f.path, nil
}
func (f *fixedPlace) PlaceCode(context.Context, scope.Path) (string, error) { return f.code, nil }

type fixedStaff struct {
	managers, supervisors []uuid.UUID
}

func (f *fixedStaff) ListCampManagers(context.Context, uuid.UUID) ([]uuid.UUID, error) {
	return f.managers, nil
}
func (f *fixedStaff) ListRegionSupervisors(context.Context, uuid.UUID) ([]uuid.UUID, error) {
	return f.supervisors, nil
}

func (f *fixedStaff) ListHolders(_ context.Context, level int, _ scope.Path) ([]uuid.UUID, error) {
	if level == domain.LevelRegionSupervisor {
		return f.supervisors, nil
	}
	return nil, nil
}

type memIssues struct {
	byID    map[uuid.UUID]*domain.Issue
	reports map[uuid.UUID]domain.Report
}

func (m *memIssues) FindSame(_ context.Context, like *domain.Issue) (*domain.Issue, error) {
	for _, i := range m.byID {
		if i.QRLabelID == like.QRLabelID && i.Item == like.Item && i.Title == like.Title && !i.Terminal() && i.Status != domain.StatusResolved {
			cp := *i
			return &cp, nil
		}
	}
	return nil, domain.ErrIssueNotFound
}
func (m *memIssues) AddReport(_ context.Context, r domain.Report) error {
	if _, ok := m.reports[r.ID]; ok {
		return domain.ErrIssueExists
	}
	m.reports[r.ID] = r
	m.byID[r.IssueID].Reports++
	return nil
}
func (m *memIssues) FindReport(_ context.Context, id uuid.UUID) (domain.Report, error) {
	r, ok := m.reports[id]
	if !ok {
		return r, domain.ErrIssueNotFound
	}
	return r, nil
}
func (m *memIssues) DropReport(_ context.Context, r domain.Report) error {
	delete(m.reports, r.ID)
	m.byID[r.IssueID].Reports--
	return nil
}
func (m *memIssues) CountPublic(_ context.Context, camp uuid.UUID, since time.Time) (int, int, error) {
	inCamp, all := 0, 0
	for _, i := range m.byID {
		if i.CreatedAt.After(since) && i.Severity != domain.SeverityCritical && i.Status != domain.StatusSuspicious && i.Status != domain.StatusPendingVerification {
			all++
			if i.Path.CampID == camp {
				inCamp++
			}
		}
	}
	return inCamp, all, nil
}

func (m *memIssues) Insert(_ context.Context, issue *domain.Issue) error {
	if m.byID == nil {
		m.byID = map[uuid.UUID]*domain.Issue{}
	}
	if m.reports == nil {
		m.reports = map[uuid.UUID]domain.Report{}
	}
	cp := *issue
	m.byID[issue.ID] = &cp
	m.reports[issue.ID] = domain.Report{ID: issue.ID, IssueID: issue.ID, LabelID: issue.QRLabelID, CreatedAt: issue.CreatedAt}
	return nil
}
func (m *memIssues) Update(_ context.Context, issue *domain.Issue) error {
	cp := *issue
	m.byID[issue.ID] = &cp
	return nil
}
func (m *memIssues) Delete(_ context.Context, id uuid.UUID) error {
	delete(m.byID, id)
	return nil
}
func (m *memIssues) FindByID(_ context.Context, id uuid.UUID) (*domain.Issue, error) {
	if iss := m.byID[id]; iss != nil {
		cp := *iss
		return &cp, nil
	}
	return nil, domain.ErrIssueNotFound
}
func (m *memIssues) LockByID(ctx context.Context, id uuid.UUID) (*domain.Issue, error) {
	return m.FindByID(ctx, id)
}
func (m *memIssues) List(context.Context, app.IssueFilter) ([]*domain.Issue, uuid.UUID, error) {
	return nil, uuid.Nil, nil
}

type memOutbox struct{ n int }

func (m *memOutbox) Insert(context.Context, uuid.UUID, string, map[string]any, time.Time) error {
	m.n++
	return nil
}

type fixedScan struct{ site *app.ScannedSite }

func (f *fixedScan) Peek(context.Context, string) (*app.ScannedSite, error) { return f.site, nil }

type bypassBot struct{}

func (bypassBot) Challenge(string, int) (string, error) { return "", nil }
func (bypassBot) Check(string, string) (string, error)  { return uuid.NewString(), nil }

type memTempUploads struct {
	key       string
	sessionID uuid.UUID
}

func (m *memTempUploads) PresignTemp(_ context.Context, _, sid uuid.UUID, ct string, _ int64, _ time.Duration) (*app.PublicPresignResult, error) {
	m.sessionID = sid
	return &app.PublicPresignResult{ObjectKey: m.key, ContentType: ct, UploadURL: "https://example/put", ExpiresAt: time.Now()}, nil
}
func (m *memTempUploads) EnsureTemp(context.Context, uuid.UUID, string, int64) error { return nil }
func (m *memTempUploads) CheckTempKey(uuid.UUID, string) error                       { return nil }

type memObjects struct{}

func (memObjects) EnsureUploaded(context.Context, uuid.UUID, string) error { return nil }
