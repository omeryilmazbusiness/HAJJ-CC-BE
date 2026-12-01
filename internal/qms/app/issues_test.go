package app_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

func TestCreateFromQRAnonymous(t *testing.T) {
	tenant := uuid.New()
	campID, regionID, sectorID := uuid.New(), uuid.New(), uuid.New()
	tentID, labelID := uuid.New(), uuid.New()
	managerID, supervisorID := uuid.New(), uuid.New()
	photoKey := "tenants/" + tenant.String() + "/media/photos/2026/12/" + uuid.New().String() + ".jpg"

	store := &memIssues{}
	outbox := &memOutbox{}
	svc := app.NewIssues(&memTx{}, store, &fixedPlace{
		path: scope.Path{SectorID: sectorID, RegionID: regionID, CampID: campID, TentID: tentID},
		code: "ARF-IRQ-C01-T001",
	}, &fixedStaff{managers: []uuid.UUID{managerID}, supervisors: []uuid.UUID{supervisorID}},
		&memObjects{}, outbox, nil, time.Now).EnablePublicReports(&fixedScan{
		site: &app.ScannedSite{
			TenantID: tenant, LabelID: labelID, Active: true, Reportable: true,
			Path: scope.Path{SectorID: sectorID, RegionID: regionID, CampID: campID, TentID: tentID},
			PlaceCode: "ARF-IRQ-C01-T001",
		},
	}, &memPublicUploads{key: photoKey}, &memPhotoKeys{})

	issue, err := svc.CreateFromQR(context.Background(), "tok", app.CreateFromQRCommand{
		Description: "water leak near AC",
		Photos:      []app.PhotoInput{{ObjectKey: photoKey, ContentType: "image/jpeg"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if issue.Source != domain.SourceQRPublic || issue.ReportedBy != uuid.Nil {
		t.Fatalf("%+v", issue)
	}
	if outbox.n != 1 {
		t.Fatalf("outbox %d", outbox.n)
	}
	if len(issue.Recipients) != 2 {
		t.Fatalf("recipients %+v", issue.Recipients)
	}
}

func TestPresignFromQRRejectsRevoked(t *testing.T) {
	svc := app.NewIssues(&memTx{}, &memIssues{}, &fixedPlace{}, &fixedStaff{}, nil, nil, nil, time.Now).
		EnablePublicReports(&fixedScan{site: &app.ScannedSite{Active: false, Reportable: true}}, &memPublicUploads{}, nil)
	_, err := svc.PresignFromQR(context.Background(), "tok", "image/jpeg")
	if err == nil {
		t.Fatal("expected revoked")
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

type memPublicUploads struct{ key string }

func (m *memPublicUploads) PresignPhoto(_ context.Context, _ uuid.UUID, ct string) (*app.PublicPresignResult, error) {
	return &app.PublicPresignResult{ObjectKey: m.key, ContentType: ct, UploadURL: "https://example/put", ExpiresAt: time.Now()}, nil
}

type memPhotoKeys struct{}

func (memPhotoKeys) CheckPhotoKey(uuid.UUID, string) error { return nil }

type memObjects struct{}

func (memObjects) EnsureUploaded(context.Context, uuid.UUID, string) error { return nil }
