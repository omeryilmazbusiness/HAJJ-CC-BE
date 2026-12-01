package app_test

import (
	"context"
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
	}, sessionkv.Bridge{Store: memKV}, bypassBot{}, temps, app.SessionConfig{IPQRLimit: 100, QRGlobalLimit: 100})

	// Force predictable session id via temps binding after OpenReportSession.
	sess, err := svc.OpenReportSession(context.Background(), "tok", "cf-ok", "", "1.2.3.4")
	if err != nil {
		t.Fatal(err)
	}
	temps.sessionID = sess.ID
	temps.key = "tenants/" + tenant.String() + "/media/temp/" + sess.ID.String() + "/" + uuid.New().String() + ".jpg"

	presign, err := svc.PresignFromQRSession(context.Background(), "tok", sess.Token, "image/jpeg", "1.2.3.4")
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

func TestStrictRequiresCode(t *testing.T) {
	svc := app.NewIssues(&memTx{}, &memIssues{}, &fixedPlace{}, &fixedStaff{}, nil, nil, nil, time.Now).
		EnableHardenedPublic(&fixedScan{site: &app.ScannedSite{
			TenantID: uuid.New(), LabelID: uuid.New(), Active: true, Reportable: true,
			AccessMode: "strict", StrictCode: "GATE-7",
		}}, sessionkv.Bridge{Store: kv.NewMemory(time.Now)}, bypassBot{}, &memTempUploads{}, app.SessionConfig{IPQRLimit: 100, QRGlobalLimit: 100})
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

	issue, err := svc.Create(ctx, app.CreateCommand{
		Title: "AC broken", Severity: domain.SeverityHigh,
		ScopeKind: scope.Tent, ScopeID: tentID,
		Photos: []app.PhotoInput{{ObjectKey: "tenants/" + tenant.String() + "/media/photos/x.jpg", ContentType: "image/jpeg"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if issue.Status != domain.StatusOpen || issue.PlaceCode != "ARF-IRQ-C01-T001" {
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

type memIssues struct{ byID map[uuid.UUID]*domain.Issue }

func (m *memIssues) Insert(_ context.Context, issue *domain.Issue) error {
	if m.byID == nil {
		m.byID = map[uuid.UUID]*domain.Issue{}
	}
	cp := *issue
	m.byID[issue.ID] = &cp
	return nil
}
func (m *memIssues) Update(_ context.Context, issue *domain.Issue) error {
	cp := *issue
	m.byID[issue.ID] = &cp
	return nil
}
func (m *memIssues) FindByID(_ context.Context, id uuid.UUID) (*domain.Issue, error) {
	if iss := m.byID[id]; iss != nil {
		cp := *iss
		return &cp, nil
	}
	return nil, domain.ErrIssueNotFound
}
func (m *memIssues) List(context.Context, app.IssueFilter) ([]*domain.Issue, error) { return nil, nil }

type memOutbox struct{ n int }

func (m *memOutbox) Insert(context.Context, uuid.UUID, string, map[string]any, time.Time) error {
	m.n++
	return nil
}

type fixedScan struct{ site *app.ScannedSite }

func (f *fixedScan) Peek(context.Context, string) (*app.ScannedSite, error) { return f.site, nil }

type bypassBot struct{}

func (bypassBot) Verify(context.Context, string, string) error { return nil }

type memTempUploads struct {
	key       string
	sessionID uuid.UUID
}

func (m *memTempUploads) PresignTemp(_ context.Context, _, sid uuid.UUID, ct string, _ time.Duration) (*app.PublicPresignResult, error) {
	m.sessionID = sid
	return &app.PublicPresignResult{ObjectKey: m.key, ContentType: ct, UploadURL: "https://example/put", ExpiresAt: time.Now()}, nil
}
func (m *memTempUploads) EnsureTemp(context.Context, uuid.UUID, string, int64) error { return nil }
func (m *memTempUploads) CheckTempKey(uuid.UUID, string) error                       { return nil }

type memObjects struct{}

func (memObjects) EnsureUploaded(context.Context, uuid.UUID, string) error { return nil }
