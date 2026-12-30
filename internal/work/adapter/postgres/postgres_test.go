package postgres_test

import (
	"context"
	"reflect"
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

func TestProgress(t *testing.T) {
	db := pg.NewDB(pgtest.App(t))
	tasks, units := postgres.NewTaskRepository(db), postgres.NewUnitRepository(db)
	now := time.Now().UTC().Truncate(time.Microsecond)
	ago := func(days int) time.Time { return now.Add(-time.Duration(days)*24*time.Hour - time.Hour) }
	tenant, elsewhere := pgtest.NewTenant(t), pgtest.NewTenant(t)
	gpm, other := seedUser(t, db, tenant, "The GPM"), seedUser(t, db, elsewhere, "Another")
	const never = -1
	// A task with one place, added and done so many days ago, with a limit in days.
	add := func(tenant, user uuid.UUID, program string, made, done, limit int, cancelled bool) {
		t.Helper()
		if err := db.WithinTenantTx(ctx, tenant, func(ctx context.Context) error {
			task, err := domain.NewTask(uuid.New(), tenant, user, scope.Path{}, domain.TaskAttributes{Title: "Check", Program: program}, nil, ago(made))
			if err != nil {
				return err
			}
			if err := tasks.Insert(ctx, task); err != nil {
				return err
			}
			unit, err := domain.NewTaskUnit(uuid.New(), tenant, task.ID, scope.Path{}, ago(made))
			if err != nil {
				return err
			}
			if err := units.Insert(ctx, unit); err != nil {
				return err
			}
			q, err := db.TenantQuerier(ctx)
			if err != nil {
				return err
			}
			status, breach, completed := domain.StatusOpen, (*time.Time)(nil), (*time.Time)(nil)
			if limit > 0 {
				at := ago(made).Add(time.Duration(limit) * 24 * time.Hour)
				breach = &at
			}
			if done != never {
				at := ago(done)
				status, completed = domain.StatusDone, &at
			}
			if cancelled {
				status = domain.StatusCancelled
			}
			_, err = q.Exec(ctx, `UPDATE tasks SET status = $2, breach_at = $3, completed_at = $4 WHERE id = $1`, task.ID, status, breach, completed)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	add(tenant, gpm, domain.ProgramCahiziye, 40, 20, 30, false)   // before the first day, in time
	add(tenant, gpm, domain.ProgramCahiziye, 10, 3, 2, false)     // too late
	add(tenant, gpm, domain.ProgramCahiziye, 5, never, 1, false)  // time is over
	add(tenant, gpm, domain.ProgramCahiziye, 0, never, 9, false)  // still has time
	add(tenant, gpm, domain.ProgramCahiziye, 9, never, 1, true)   // cancelled
	add(tenant, gpm, domain.ProgramImtithal, 1, never, 0, false)  // no limit
	add(tenant, gpm, domain.ProgramCustom, 9, 1, 1, false)        // no programme
	add(elsewhere, other, domain.ProgramCahiziye, 9, 1, 1, false) // another company

	want := &domain.Progress{
		Places: []domain.PlaceProgress{{Program: domain.ProgramCahiziye, Total: 4, Done: 2}, {Program: domain.ProgramImtithal, Total: 1}},
		History: []domain.SectorHistory{
			{Program: domain.ProgramCahiziye, Total: [domain.HistoryDays]int{1, 1, 1, 1, 2, 2, 2, 2, 2, 3, 3, 3, 3, 3, 4}, Done: [domain.HistoryDays]int{1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 2, 2, 2, 2}},
			{Program: domain.ProgramImtithal, Total: [domain.HistoryDays]int{13: 1, 14: 1}},
		},
		Limits: []domain.SectorLimits{{Due: 3, InTime: 1}},
	}
	for _, byTent := range []bool{false, true} {
		var got *domain.Progress
		if err := db.WithinTenantTx(ctx, tenant, func(ctx context.Context) error {
			var err error
			got, err = tasks.Progress(ctx, scope.All(), now, byTent)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("progress, by tent %v\n got %+v\nwant %+v", byTent, got, want)
		}
	}
}
