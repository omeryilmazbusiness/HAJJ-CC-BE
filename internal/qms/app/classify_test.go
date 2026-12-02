package app_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

type memHistory struct{ rows []domain.ClassificationRecord }

func (m *memHistory) Append(_ context.Context, rec domain.ClassificationRecord) error {
	m.rows = append(m.rows, rec)
	return nil
}

func (m *memHistory) List(_ context.Context, issueID uuid.UUID) ([]domain.ClassificationRecord, error) {
	var out []domain.ClassificationRecord
	for _, r := range m.rows {
		if r.IssueID == issueID {
			out = append(out, r)
		}
	}
	return out, nil
}

type classifyFixture struct {
	svc      *app.Issues
	store    *memIssues
	history  *memHistory
	outbox   *memOutbox
	tenant   uuid.UUID
	tent     uuid.UUID
	reporter context.Context
	manager  context.Context
	outsider context.Context
}

func newClassifyFixture(t *testing.T) *classifyFixture {
	t.Helper()
	tenant := uuid.New()
	path := scope.Path{SectorID: uuid.New(), RegionID: uuid.New(), CampID: uuid.New(), TentID: uuid.New()}
	otherPath := scope.Path{SectorID: uuid.New(), RegionID: uuid.New(), CampID: uuid.New(), TentID: uuid.New()}
	grant := func(p scope.Path, perms ...authz.Permission) []authz.Grant {
		return []authz.Grant{{RoleID: uuid.New(), Level: 40, Kind: scope.Tent, Path: p, Permissions: perms}}
	}
	reporter := authz.With(context.Background(), authz.NewPrincipal(uuid.New(), tenant, uuid.New(),
		grant(path, authz.QMSIssueCreate)))
	manager := authz.With(context.Background(), authz.NewPrincipal(uuid.New(), tenant, uuid.New(),
		grant(path, authz.QMSIssueManage)))
	outsider := authz.With(context.Background(), authz.NewPrincipal(uuid.New(), tenant, uuid.New(),
		grant(otherPath, authz.QMSIssueManage)))

	f := &classifyFixture{
		store:    &memIssues{byID: map[uuid.UUID]*domain.Issue{}},
		history:  &memHistory{},
		outbox:   &memOutbox{},
		tenant:   tenant,
		tent:     path.TentID,
		reporter: reporter,
		manager:  manager,
		outsider: outsider,
	}
	f.svc = app.NewIssues(&memTx{}, f.store, &fixedPlace{path: path, code: "ARF-IRQ-C01-T001"},
		&fixedStaff{}, &memObjects{}, f.outbox, nil, time.Now).WithClassificationLog(f.history)
	return f
}

func (f *classifyFixture) openIssue(t *testing.T, severity string) uuid.UUID {
	t.Helper()
	iss, err := f.svc.Create(f.reporter, app.CreateCommand{
		Title: "AC leaking", Description: "water under the unit", Severity: severity,
		ScopeKind: scope.Tent, ScopeID: f.tent,
		Photos: []app.PhotoInput{{ObjectKey: "tenants/" + f.tenant.String() + "/media/photos/a.jpg", ContentType: "image/jpeg"}},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	return iss.ID
}

func TestClassifySetsCategorySeverityAndAppendsHistory(t *testing.T) {
	f := newClassifyFixture(t)
	id := f.openIssue(t, domain.SeverityNormal)

	if got := f.store.byID[id].Classification; got != domain.ClassManual {
		t.Fatalf("new issue classification = %q, want %q", got, domain.ClassManual)
	}

	iss, err := f.svc.Classify(f.manager, id, app.ClassifyCommand{
		Category: domain.CategoryHVAC, Severity: domain.SeverityHigh, Note: "confirmed water leak",
	})
	if err != nil {
		t.Fatalf("classify: %v", err)
	}
	if iss.Classification != domain.ClassReviewed || iss.Category != domain.CategoryHVAC || iss.EffectiveSeverity() != domain.SeverityHigh {
		t.Fatalf("unexpected issue state: %+v", iss)
	}

	// A second classification appends a new history row rather than editing.
	if _, err := f.svc.Classify(f.manager, id, app.ClassifyCommand{
		Category: domain.CategoryPlumbing, Severity: domain.SeverityNormal, Note: "actually a pipe",
	}); err != nil {
		t.Fatalf("reclassify: %v", err)
	}
	hist, err := f.svc.ClassificationHistory(f.manager, id)
	if err != nil {
		t.Fatalf("history: %v", err)
	}
	if len(hist) != 2 || hist[0].Category != domain.CategoryHVAC || hist[1].Category != domain.CategoryPlumbing {
		t.Fatalf("history = %+v", hist)
	}
	if hist[0].Source != domain.ClassSourceHuman || hist[0].ActorID == uuid.Nil {
		t.Fatalf("expected human actor in history: %+v", hist[0])
	}
}

func TestLoweringCriticalRequiresNote(t *testing.T) {
	f := newClassifyFixture(t)
	id := f.openIssue(t, domain.SeverityCritical)

	_, err := f.svc.Classify(f.manager, id, app.ClassifyCommand{
		Category: domain.CategoryStructure, Severity: domain.SeverityLow,
	})
	if !errors.Is(err, domain.ErrClassificationNote) {
		t.Fatalf("lowering critical without note: got %v, want ErrClassificationNote", err)
	}

	iss, err := f.svc.Classify(f.manager, id, app.ClassifyCommand{
		Category: domain.CategoryStructure, Severity: domain.SeverityLow, Note: "false alarm, valve closed",
	})
	if err != nil {
		t.Fatalf("lowering critical with note: %v", err)
	}
	if iss.EffectiveSeverity() != domain.SeverityLow {
		t.Fatalf("effective severity = %q, want low", iss.EffectiveSeverity())
	}
}

func TestClassifyRejectsInvalidVocabularyAndPermissions(t *testing.T) {
	f := newClassifyFixture(t)
	id := f.openIssue(t, domain.SeverityNormal)

	if _, err := f.svc.Classify(f.reporter, id, app.ClassifyCommand{
		Category: domain.CategoryHVAC, Severity: domain.SeverityNormal,
	}); err == nil {
		t.Fatal("reporter without qms.issue.manage must be forbidden")
	}

	if _, err := f.svc.Classify(f.outsider, id, app.ClassifyCommand{
		Category: domain.CategoryHVAC, Severity: domain.SeverityNormal,
	}); !errors.Is(err, scope.ErrOutOfScope) {
		t.Fatalf("outsider: got %v, want ErrOutOfScope", err)
	}

	if _, err := f.svc.Classify(f.manager, id, app.ClassifyCommand{
		Category: "unknown_bucket", Severity: domain.SeverityNormal,
	}); !errors.Is(err, domain.ErrClassificationInvalid) {
		t.Fatalf("invalid category: got %v, want ErrClassificationInvalid", err)
	}
}

func TestRejectedIssueIsNotClassifiable(t *testing.T) {
	f := newClassifyFixture(t)
	id := f.openIssue(t, domain.SeverityNormal)

	if _, err := f.svc.Reject(f.manager, id); err != nil {
		t.Fatalf("reject: %v", err)
	}
	if _, err := f.svc.Classify(f.manager, id, app.ClassifyCommand{
		Category: domain.CategoryOther, Severity: domain.SeverityLow,
	}); !errors.Is(err, domain.ErrNotClassifiable) {
		t.Fatalf("rejected issue: got %v, want ErrNotClassifiable", err)
	}
}
