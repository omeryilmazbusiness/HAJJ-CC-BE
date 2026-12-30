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

func TestBlockSkipsLevelsNobodyHolds(t *testing.T) {
	path := scope.Path{SectorID: uuid.New(), RegionID: uuid.New(), CampID: uuid.New()}
	tenant, supervisor := uuid.New(), uuid.New()
	as := func(user uuid.UUID, level int, kind scope.Kind, at scope.Path) context.Context {
		return authz.With(context.Background(), authz.NewPrincipal(user, tenant, uuid.New(), []authz.Grant{
			{Level: level, Kind: kind, Path: at, Permissions: []authz.Permission{authz.QMSIssueManage}},
		}))
	}
	manager := as(uuid.New(), domain.LevelCampManager, scope.Camp, path)
	above := as(supervisor, domain.LevelRegionSupervisor, scope.Region, scope.Path{SectorID: path.SectorID, RegionID: path.RegionID})
	// The company may call and rank the role that manages everything as it likes.
	boss := as(uuid.New(), 25, scope.Company, scope.Path{})

	issue, err := domain.CreateIssue(uuid.New(), tenant, uuid.New(), "Broken AC", "", "", "", path, "ARF-IRQ-C1", uuid.Nil,
		[]domain.Attachment{{ObjectKey: "a.jpg", ContentType: "image/jpeg"}}, nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	store, staff := &memIssues{}, &fixedStaff{supervisors: []uuid.UUID{supervisor}}
	_ = store.Insert(context.Background(), issue)
	s := app.NewIssues(memTx{}, store, &fixedPlace{path: path}, staff, memObjects{}, &memOutbox{}, nil, time.Now)

	got, err := s.Block(manager, issue.ID, app.ReviewCommand{Note: "No spare part"})
	if err != nil || got.HeldBy != domain.LevelRegionSupervisor || len(got.Recipients) != 1 {
		t.Fatalf("block by the manager: %+v %v", got, err)
	}
	if got, err = s.Block(above, issue.ID, app.ReviewCommand{Note: "None here"}); err != nil || got.HeldBy != domain.LevelGPM {
		t.Fatalf("block by the supervisor goes to the GPM, there is no general manager: %+v %v", got, err)
	}
	if _, err = s.Return(above, issue.ID, app.ReviewCommand{Note: "Late"}); !errors.Is(err, domain.ErrNotYours) {
		t.Fatalf("the supervisor cannot answer for the GPM: %v", err)
	}
	if got, err = s.Return(boss, issue.ID, app.ReviewCommand{Note: "Use camp 3"}); err != nil || got.Status != domain.StatusInProgress {
		t.Fatalf("the GPM returns it: %+v %v", got, err)
	}
	elsewhere := as(uuid.New(), domain.LevelCampManager, scope.Camp, scope.Path{SectorID: path.SectorID, RegionID: path.RegionID, CampID: uuid.New()})
	if _, err = s.Block(elsewhere, issue.ID, app.ReviewCommand{Note: "x"}); !errors.Is(err, scope.ErrOutOfScope) {
		t.Fatalf("another camp: %v", err)
	}
}
