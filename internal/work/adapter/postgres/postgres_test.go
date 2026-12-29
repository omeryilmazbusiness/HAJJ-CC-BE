package postgres_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg/pgtest"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/work/adapter/postgres"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/work/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/work/domain"
)

var ctx = context.Background()

func seedUser(t *testing.T, db *pg.DB, tenantID uuid.UUID, name string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	err := db.WithinTenantTx(ctx, tenantID, func(ctx context.Context) error {
		q, err := db.TenantQuerier(ctx)
		if err != nil {
			return err
		}
		_, err = q.Exec(ctx, `INSERT INTO users
			(id, tenant_id, email, full_name, status, password_hash, must_change_password, created_at, updated_at)
			VALUES ($1,$2,$3,$4,'active','hash',false,$5,$5)`, id, tenantID, id.String()+"@example.test", name, time.Now().UTC())
		return err
	})
	if err != nil {
		t.Fatalf("seed user: %v", err)
	}
	return id
}

func TestNumbersBlockedPlacesAndLog(t *testing.T) {
	db := pg.NewDB(pgtest.App(t))
	tasks, units, history := postgres.NewTaskRepository(db), postgres.NewUnitRepository(db), postgres.NewLogRepository(db)
	now := time.Now().UTC().Truncate(time.Microsecond)
	first, second := pgtest.NewTenant(t), pgtest.NewTenant(t)
	add := func(tenant, user uuid.UUID, at time.Time) *domain.Task {
		t.Helper()
		task, err := domain.NewTask(uuid.New(), tenant, user, scope.Path{}, domain.TaskAttributes{Title: "Check", Program: domain.ProgramCahiziye}, nil, at)
		if err != nil {
			t.Fatal(err)
		}
		task.UnitsTotal = 1
		if err := db.WithinTenantTx(ctx, tenant, func(ctx context.Context) error { return tasks.Insert(ctx, task) }); err != nil {
			t.Fatal(err)
		}
		return task
	}
	gpm, other := seedUser(t, db, first, "The GPM"), seedUser(t, db, second, "Another")
	one, two, theirs := add(first, gpm, now.Add(-time.Hour)), add(first, gpm, now), add(second, other, now)
	if one.Number != 1 || two.Number != 2 || theirs.Number != 1 {
		t.Fatalf("numbers %d %d %d", one.Number, two.Number, theirs.Number)
	}
	err := db.WithinTenantTx(ctx, first, func(ctx context.Context) error {
		unit, err := domain.NewTaskUnit(uuid.New(), first, one.ID, scope.Path{}, now)
		if err != nil {
			return err
		}
		if err := units.Insert(ctx, unit); err != nil {
			return err
		}
		if err := unit.Block("No spare unit", now); err != nil {
			return err
		}
		if err := units.Update(ctx, unit); err != nil {
			return err
		}
		rows, err := units.ListByTask(ctx, one.ID)
		if err != nil {
			return err
		}
		if len(rows) != 1 || rows[0].Status != domain.StatusBlocked || rows[0].BlockReason != "No spare unit" {
			t.Errorf("units %+v", rows)
		}
		one.SyncFromUnits(domain.AggregateUnits(rows), now.Add(time.Minute))
		if err := tasks.Update(ctx, one); err != nil {
			return err
		}
		for i, e := range []domain.LogEntry{
			{Action: domain.LogAssigned, PersonID: gpm}, {Action: domain.LogBlocked, UnitID: unit.ID, Note: "No spare unit"},
		} {
			e.ID, e.TenantID, e.TaskID, e.ActorID, e.At = uuid.New(), first, one.ID, gpm, now.Add(time.Duration(i)*time.Second)
			if err := history.Insert(ctx, &e); err != nil {
				return err
			}
		}
		log, err := history.ListByTask(ctx, one.ID)
		if err != nil {
			return err
		}
		if len(log) != 2 || log[0].PersonName != "The GPM" || log[1].ActorName != "The GPM" || log[1].UnitID != unit.ID || log[1].Note != "No spare unit" {
			t.Errorf("log %+v", log)
		}
		changed, err := tasks.List(ctx, app.TaskFilter{Visible: scope.All(), ChangedSince: now.Add(time.Second), Limit: 10})
		if err != nil {
			return err
		}
		if len(changed) != 1 || changed[0].ID != one.ID || changed[0].UnitsBlocked != 1 || changed[0].Number != 1 {
			t.Errorf("changed %+v", changed)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
