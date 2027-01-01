package postgres_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/notify/adapter/postgres"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/notify/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg/pgtest"
)

type fixture struct {
	t      *testing.T
	db     *pg.DB
	tenant uuid.UUID
	now    time.Time
}

func (f fixture) in(fn func(ctx context.Context) error) {
	f.t.Helper()
	if err := f.db.WithinTenantTx(context.Background(), f.tenant, fn); err != nil {
		f.t.Fatal(err)
	}
}

func (f fixture) exec(query string, args ...any) {
	f.t.Helper()
	f.in(func(ctx context.Context) error {
		q, err := f.db.TenantQuerier(ctx)
		if err != nil {
			return err
		}
		_, err = q.Exec(ctx, query, args...)
		return err
	})
}

// person returns a user with a session.
func (f fixture) person() (user, session uuid.UUID) {
	f.t.Helper()
	user, session = uuid.New(), uuid.New()
	f.exec(`INSERT INTO users (id, tenant_id, email, full_name, status, password_hash, must_change_password, created_at, updated_at)
		VALUES ($1,$2,$3,'Somebody','active','hash',false,$4,$4)`, user, f.tenant, user.String()+"@example.test", f.now)
	f.exec(`INSERT INTO sessions (id, tenant_id, user_id, refresh_hash, remember, device_name, ip, user_agent, created_at, last_used_at, expires_at)
		VALUES ($1,$2,$3,$4,true,'','','',$5,$5,$6)`, session, f.tenant, user, session[:], f.now, f.now.Add(time.Hour))
	return user, session
}

func setup(t *testing.T) (fixture, *postgres.Store) {
	db := pg.NewDB(pgtest.App(t))
	return fixture{t: t, db: db, tenant: pgtest.NewTenant(t), now: time.Now().UTC().Truncate(time.Microsecond)}, postgres.NewStore(db)
}

func TestPhonesAndMessages(t *testing.T) {
	f, store := setup(t)
	amir, session := f.person()
	manager, managerSession := f.person()
	device := func(user, session uuid.UUID, endpoint string) domain.Device {
		return domain.Device{
			ID: uuid.New(), TenantID: f.tenant, UserID: user, SessionID: session, Endpoint: endpoint,
			P256dh: make([]byte, 65), Auth: make([]byte, 16), Language: "tr", UpdatedAt: f.now,
		}
	}
	phone, tablet := device(amir, session, "https://a/1"), device(amir, session, "https://a/2")
	// The same browser, used by somebody else afterwards.
	taken := device(manager, managerSession, "https://a/2")
	f.in(func(ctx context.Context) error {
		for _, d := range []domain.Device{phone, tablet, taken} {
			if err := store.Save(ctx, d); err != nil {
				return err
			}
		}
		phone.Language = "ar"
		return store.Save(ctx, phone)
	})
	devices := func(users ...uuid.UUID) (out []uuid.UUID) {
		f.in(func(ctx context.Context) error {
			found, err := store.DevicesOf(ctx, users, f.now)
			for _, d := range found {
				out = append(out, d.ID)
			}
			return err
		})
		return out
	}
	if got := devices(amir); !slices.Equal(got, []uuid.UUID{phone.ID}) {
		t.Fatalf("phones of the amir: %v", got)
	}

	message := func(d domain.Device, urgent bool, at time.Time) domain.Message {
		return domain.Message{ID: uuid.New(), Device: d, Title: "T", Body: "B", About: domain.AboutTask, Subject: uuid.New(), Urgent: urgent, CreatedAt: at}
	}
	normal, urgent, old := message(phone, false, f.now), message(phone, true, f.now), message(taken, false, f.now.Add(-time.Hour))
	claim := func(at time.Time, limit int) (out []domain.Message) {
		f.in(func(ctx context.Context) (err error) {
			out, err = store.Claim(ctx, at, at.Add(time.Minute), limit)
			return err
		})
		return out
	}
	f.in(func(ctx context.Context) error {
		if err := store.Queue(ctx, f.tenant, []domain.Message{normal, urgent, old}); err != nil {
			return err
		}
		return store.Expire(ctx, f.now.Add(-time.Minute))
	})
	first := claim(f.now, 1)
	if len(first) != 1 || first[0].ID != urgent.ID || first[0].Device.Endpoint != phone.Endpoint || first[0].Device.Language != "ar" {
		t.Fatalf("first %+v", first)
	}
	if rest := claim(f.now, 9); len(rest) != 1 || rest[0].ID != normal.ID {
		t.Fatalf("rest %+v", rest)
	}
	f.in(func(ctx context.Context) error {
		if err := store.Done(ctx, []uuid.UUID{urgent.ID}); err != nil {
			return err
		}
		return store.Retry(ctx, normal.ID, f.now.Add(time.Hour))
	})
	if got := claim(f.now.Add(10*time.Minute), 9); len(got) != 0 {
		t.Fatalf("too early: %+v", got)
	}
	if got := claim(f.now.Add(2*time.Hour), 9); len(got) != 1 || got[0].Attempts != 1 {
		t.Fatalf("second try: %+v", got)
	}

	// Another company sees nothing.
	if other := (fixture{t: t, db: f.db, tenant: pgtest.NewTenant(t), now: f.now}); true {
		other.in(func(ctx context.Context) error {
			if found, err := store.DevicesOf(ctx, []uuid.UUID{amir, manager}, f.now); err != nil || len(found) != 0 {
				t.Errorf("another company: %v, %v", found, err)
			}
			return nil
		})
	}

	// After signing out nothing comes any more.
	f.exec(`UPDATE sessions SET revoked_at = $2, revoke_reason = 'logout' WHERE id = $1`, session, f.now)
	if got := devices(amir, manager); !slices.Equal(got, []uuid.UUID{taken.ID}) {
		t.Errorf("after signing out: %v", got)
	}
	f.in(func(ctx context.Context) error {
		if err := store.Delete(ctx, amir, taken.ID); err != nil { // not the amir's
			return err
		}
		return store.Forget(ctx, []uuid.UUID{phone.ID})
	})
	if got := claim(f.now.Add(9*time.Hour), 9); len(got) != 0 || len(devices(manager)) != 1 {
		t.Errorf("after the phone is gone: %+v", got)
	}
}

func TestFactsOfWhatIsNotThere(t *testing.T) {
	f, store := setup(t)
	f.in(func(ctx context.Context) error {
		if _, ok, err := store.Issue(ctx, uuid.New()); ok || err != nil {
			t.Errorf("issue: %v %v", ok, err)
		}
		if _, ok, err := store.Task(ctx, uuid.New(), uuid.Nil); ok || err != nil {
			t.Errorf("task: %v %v", ok, err)
		}
		if _, ok, err := store.Announcement(ctx, uuid.New()); ok || err != nil {
			t.Errorf("announcement: %v %v", ok, err)
		}
		return nil
	})
}
