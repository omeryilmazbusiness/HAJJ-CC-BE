package postgres_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/audit/adapter/postgres"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg/pgtest"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/audit"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/reqinfo"
)

var ctx = context.Background()

type row struct {
	TenantID   uuid.UUID
	At         time.Time
	ActorType  string
	ActorID    *uuid.UUID
	Action     string
	EntityType string
	EntityID   *uuid.UUID
	Before     *string
	After      *string
	Details    *string
	RequestID  string
	IP         string
	UserAgent  string
}

// rows reads the tenant's log, oldest first, the way the API role sees it.
func rows(t *testing.T, db *pg.DB, tenantID uuid.UUID) []row {
	t.Helper()
	var out []row
	err := db.WithinTenantTx(ctx, tenantID, func(ctx context.Context) error {
		q, err := db.TenantQuerier(ctx)
		if err != nil {
			return err
		}
		found, err := q.Query(ctx, `
			SELECT tenant_id, occurred_at, actor_type, actor_id, action, entity_type, entity_id,
			       before::text, after::text, details::text, request_id, ip, user_agent
			FROM audit_log ORDER BY id`)
		if err != nil {
			return err
		}
		defer found.Close()
		for found.Next() {
			var r row
			if err := found.Scan(&r.TenantID, &r.At, &r.ActorType, &r.ActorID, &r.Action, &r.EntityType, &r.EntityID,
				&r.Before, &r.After, &r.Details, &r.RequestID, &r.IP, &r.UserAgent); err != nil {
				return err
			}
			out = append(out, r)
		}
		return found.Err()
	})
	if err != nil {
		t.Fatalf("read audit log: %v", err)
	}
	return out
}

func sameJSON(t *testing.T, got *string, want string) bool {
	t.Helper()
	if got == nil {
		return false
	}
	var a, b any
	if err := json.Unmarshal([]byte(*got), &a); err != nil {
		t.Fatalf("stored value is not JSON: %v", err)
	}
	if err := json.Unmarshal([]byte(want), &b); err != nil {
		t.Fatal(err)
	}
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	return string(ja) == string(jb)
}

func TestRecordStoresTheWholeEntry(t *testing.T) {
	db := pg.NewDB(pgtest.App(t))
	recorder := postgres.NewRecorder(db)
	tenantID := pgtest.NewTenant(t)
	actor, entity := uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())
	at := time.Date(2026, 5, 20, 6, 0, 0, 0, time.UTC)

	request := reqinfo.With(ctx, reqinfo.Info{RequestID: "req-123", ClientIP: "203.0.113.7", UserAgent: "FieldApp/1.0"})
	err := db.WithinTenantTx(request, tenantID, func(ctx context.Context) error {
		return recorder.Record(ctx, audit.Entry{
			At: at, Actor: audit.User(actor), Action: "role.updated", EntityType: "role", EntityID: entity,
			Before:  map[string]any{"name": "Amir", "level": 50},
			After:   map[string]any{"name": "Senior Amir", "level": 45},
			Details: map[string]any{"reason": "reorganisation"},
		})
	})
	if err != nil {
		t.Fatalf("record: %v", err)
	}

	log := rows(t, db, tenantID)
	if len(log) != 1 {
		t.Fatalf("%d entries, want 1", len(log))
	}
	got := log[0]
	if got.TenantID != tenantID || !got.At.Equal(at) || got.ActorType != "user" || got.ActorID == nil || *got.ActorID != actor ||
		got.Action != "role.updated" || got.EntityType != "role" || got.EntityID == nil || *got.EntityID != entity {
		t.Errorf("who, what, when or which record is wrong: %+v", got)
	}
	if got.RequestID != "req-123" || got.IP != "203.0.113.7" || got.UserAgent != "FieldApp/1.0" {
		t.Errorf("request facts: %q, %q, %q", got.RequestID, got.IP, got.UserAgent)
	}
	if !sameJSON(t, got.Before, `{"name":"Amir","level":50}`) || !sameJSON(t, got.After, `{"name":"Senior Amir","level":45}`) ||
		!sameJSON(t, got.Details, `{"reason":"reorganisation"}`) {
		t.Errorf("before/after/details: %v, %v, %v", got.Before, got.After, got.Details)
	}
}

// An action with no user behind it, about no particular record and with
// nothing to compare: absent values are stored as NULL, not as "null" or as a
// zero id that would look like a record.
func TestRecordStoresAbsentValuesAsNull(t *testing.T) {
	db := pg.NewDB(pgtest.App(t))
	recorder := postgres.NewRecorder(db)
	tenantID := pgtest.NewTenant(t)

	// No request either: a background job records with an empty context.
	err := db.WithinTenantTx(ctx, tenantID, func(ctx context.Context) error {
		for _, actor := range []audit.Actor{audit.Platform(), audit.System()} {
			if err := recorder.Record(ctx, audit.Entry{At: time.Now(), Actor: actor, Action: "tenant.checked", EntityType: "tenant"}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("record: %v", err)
	}

	log := rows(t, db, tenantID)
	if len(log) != 2 || log[0].ActorType != "platform" || log[1].ActorType != "system" {
		t.Fatalf("unexpected log: %+v", log)
	}
	for _, got := range log {
		if got.ActorID != nil || got.EntityID != nil || got.Before != nil || got.After != nil || got.Details != nil {
			t.Errorf("an absent value was stored: %+v", got)
		}
		if got.RequestID != "" || got.IP != "" || got.UserAgent != "" {
			t.Errorf("request facts outside a request: %+v", got)
		}
	}
}

func TestRecordRefusesIncompleteEntries(t *testing.T) {
	db := pg.NewDB(pgtest.App(t))
	recorder := postgres.NewRecorder(db)
	tenantID := pgtest.NewTenant(t)
	complete := audit.Entry{At: time.Now(), Actor: audit.System(), Action: "x.done", EntityType: "x"}

	for name, mutate := range map[string]func(*audit.Entry){
		"no action":      func(e *audit.Entry) { e.Action = "" },
		"no entity type": func(e *audit.Entry) { e.EntityType = "" },
		"no time":        func(e *audit.Entry) { e.At = time.Time{} },
		// A user is always a particular user; the table insists.
		"a user without an id": func(e *audit.Entry) { e.Actor = audit.Actor{Type: audit.ActorUser} },
		"an unknown actor":     func(e *audit.Entry) { e.Actor = audit.Actor{Type: "robot"} },
		"an unmarshalable value": func(e *audit.Entry) {
			e.After = map[string]any{"fn": func() {}}
		},
	} {
		entry := complete
		mutate(&entry)
		err := db.WithinTenantTx(ctx, tenantID, func(ctx context.Context) error { return recorder.Record(ctx, entry) })
		if err == nil {
			t.Errorf("%s: recorded", name)
		}
	}
	if log := rows(t, db, tenantID); len(log) != 0 {
		t.Errorf("%d refused entries were stored", len(log))
	}
}

// The log tells what happened. An entry for a change that was rolled back
// would be a lie, so it shares the change's transaction.
func TestEntryCommitsOrRollsBackWithItsTransaction(t *testing.T) {
	db := pg.NewDB(pgtest.App(t))
	recorder := postgres.NewRecorder(db)
	tenantID := pgtest.NewTenant(t)
	entry := audit.Entry{At: time.Now(), Actor: audit.System(), Action: "x.done", EntityType: "x"}

	failure := errors.New("the change failed")
	err := db.WithinTenantTx(ctx, tenantID, func(ctx context.Context) error {
		if err := recorder.Record(ctx, entry); err != nil {
			return err
		}
		return failure
	})
	if !errors.Is(err, failure) {
		t.Fatalf("got %v", err)
	}
	if log := rows(t, db, tenantID); len(log) != 0 {
		t.Errorf("an entry survived its rolled-back transaction: %+v", log)
	}

	if err := recorder.Record(ctx, entry); !errors.Is(err, pg.ErrNoTenantScope) {
		t.Errorf("recording outside a tenant transaction: got %v, want ErrNoTenantScope", err)
	}
}

// The tenant of an entry is the tenant of the transaction, and a tenant reads
// only its own log.
func TestLogIsTenantScoped(t *testing.T) {
	db := pg.NewDB(pgtest.App(t))
	recorder := postgres.NewRecorder(db)
	acme, globex := pgtest.NewTenant(t), pgtest.NewTenant(t)

	for tenantID, action := range map[uuid.UUID]string{acme: "acme.done", globex: "globex.done"} {
		err := db.WithinTenantTx(ctx, tenantID, func(ctx context.Context) error {
			return recorder.Record(ctx, audit.Entry{At: time.Now(), Actor: audit.System(), Action: action, EntityType: "x"})
		})
		if err != nil {
			t.Fatalf("record: %v", err)
		}
	}
	for tenantID, action := range map[uuid.UUID]string{acme: "acme.done", globex: "globex.done"} {
		log := rows(t, db, tenantID)
		if len(log) != 1 || log[0].Action != action || log[0].TenantID != tenantID {
			t.Errorf("tenant %s reads %+v, want its own entry %q only", tenantID, log, action)
		}
	}
}

// Append-only is not a convention of the code: the API's database role holds
// no privilege to rewrite history.
func TestAPIRoleCannotRewriteTheLog(t *testing.T) {
	db := pg.NewDB(pgtest.App(t))
	recorder := postgres.NewRecorder(db)
	tenantID := pgtest.NewTenant(t)
	err := db.WithinTenantTx(ctx, tenantID, func(ctx context.Context) error {
		return recorder.Record(ctx, audit.Entry{At: time.Now(), Actor: audit.System(), Action: "x.done", EntityType: "x"})
	})
	if err != nil {
		t.Fatalf("record: %v", err)
	}

	for name, statement := range map[string]string{
		"update":   "UPDATE audit_log SET action = 'nothing.happened'",
		"delete":   "DELETE FROM audit_log",
		"truncate": "TRUNCATE audit_log",
	} {
		err := db.WithinTenantTx(ctx, tenantID, func(ctx context.Context) error {
			q, err := db.TenantQuerier(ctx)
			if err != nil {
				return err
			}
			_, err = q.Exec(ctx, statement)
			return err
		})
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
			t.Errorf("%s as the API role: got %v, want insufficient_privilege", name, err)
		}
	}
	if log := rows(t, db, tenantID); len(log) != 1 || log[0].Action != "x.done" {
		t.Errorf("the log changed: %+v", log)
	}
}
