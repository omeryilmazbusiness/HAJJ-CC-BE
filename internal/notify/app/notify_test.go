package app

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/notify/domain"
)

var (
	ctx                                              = context.Background()
	manager, supervisor, gm, amir, assignee, subject = id(1), id(2), id(3), id(4), id(5), id(9)
)

func id(n byte) uuid.UUID { return uuid.UUID{15: n} }

type world struct {
	issue IssueFacts
	task  TaskFacts
	news  NewsFacts
	sent  []domain.Message

	due       []domain.Message
	done      []uuid.UUID
	forgotten []uuid.UUID
	retried   []uuid.UUID
}

func (w *world) Issue(context.Context, uuid.UUID) (IssueFacts, bool, error) {
	return w.issue, true, nil
}
func (w *world) Task(context.Context, uuid.UUID, uuid.UUID) (TaskFacts, bool, error) {
	return w.task, true, nil
}
func (w *world) Announcement(context.Context, uuid.UUID) (NewsFacts, bool, error) {
	return w.news, true, nil
}

func (w *world) NextAbove(_ context.Context, who uuid.UUID) ([]uuid.UUID, error) {
	return map[uuid.UUID][]uuid.UUID{amir: {manager}, assignee: {manager}, manager: {supervisor}, supervisor: {gm}}[who], nil
}

func (w *world) DevicesOf(_ context.Context, users []uuid.UUID, _ time.Time) ([]domain.Device, error) {
	out := make([]domain.Device, len(users))
	for i, u := range users {
		out[i] = domain.Device{ID: u, UserID: u, Language: "tr"}
	}
	return out, nil
}

func (w *world) Queue(_ context.Context, _ uuid.UUID, m []domain.Message) error {
	w.sent = append(w.sent, m...)
	return nil
}

func TestWhoHearsOfWhat(t *testing.T) {
	issue := IssueFacts{
		Title: "Cooling", Severity: "normal", Open: true, Reporter: amir, Managers: []uuid.UUID{manager},
		Supervisors: []uuid.UUID{supervisor}, Holders: []uuid.UUID{gm}, LastSubmitter: manager, LastNote: "No part",
	}
	with := func(change func(*IssueFacts)) *world {
		i := issue
		change(&i)
		return &world{issue: i}
	}
	plain := with(func(*IssueFacts) {})
	task := &world{task: TaskFacts{Title: "Check", Assignee: assignee, Doers: []uuid.UUID{amir}, ReturnNote: "Photo is dark"}}
	unassigned := &world{task: TaskFacts{Title: "Check"}}
	news := &world{news: NewsFacts{Title: "Gate", Author: gm, Readers: []uuid.UUID{gm, amir}}}
	for _, v := range []struct {
		event string
		w     *world
		by    uuid.UUID
		want  []uuid.UUID
		title string
	}{
		{"qms.issue.opened", plain, amir, []uuid.UUID{manager}, "Yeni sorun"},
		{"qms.issue.opened", plain, manager, nil, ""},
		{"qms.issue.opened", with(func(i *IssueFacts) { i.Managers = nil }), amir, []uuid.UUID{supervisor}, ""},
		{"qms.issue.opened", with(func(i *IssueFacts) { i.Severity = "critical" }), amir, []uuid.UUID{manager, supervisor}, ""},
		{"qms.issue.opened", with(func(i *IssueFacts) { i.Open = false }), amir, nil, ""},
		{"qms.issue.acknowledged", plain, manager, nil, ""},
		{"qms.issue.blocked", plain, manager, []uuid.UUID{gm}, ""},
		// Only the GPM approves, who works on the web.
		{"qms.issue.resolved", plain, manager, nil, ""},
		{"qms.issue.returned", plain, supervisor, []uuid.UUID{manager}, ""},
		{"qms.issue.closed", plain, supervisor, []uuid.UUID{amir, manager}, ""},
		{"qms.issue.rejected", plain, manager, []uuid.UUID{amir}, ""},
		{"task.assigned", task, manager, []uuid.UUID{assignee}, "Yeni görevin var"},
		{"task.created", unassigned, manager, nil, ""},
		{"task.ready_to_test", task, amir, []uuid.UUID{manager}, ""},
		{"task.returned", task, manager, []uuid.UUID{assignee, amir}, ""},
		{"task.completed", task, manager, []uuid.UUID{assignee, amir}, ""},
		{"task.sla_warned", task, uuid.Nil, []uuid.UUID{assignee}, ""},
		{"task.sla_breached", task, uuid.Nil, []uuid.UUID{assignee, manager}, ""},
		{"task.cancelled", task, manager, nil, ""},
		{"announcement.published", news, uuid.Nil, []uuid.UUID{amir}, "Duyuru: Gate"},
	} {
		key := "issue_id"
		switch v.w {
		case task, unassigned:
			key = "task_id"
		case news:
			key = "announcement_id"
		}
		payload, _ := json.Marshal(map[string]any{key: subject, "by": v.by})
		v.w.sent = nil
		if err := NewAnnouncer(v.w, v.w, v.w, time.Now).Tell(ctx, id(7), Event{Type: v.event, Payload: payload}); err != nil {
			t.Fatal(err)
		}
		var got []uuid.UUID
		for _, m := range v.w.sent {
			got = append(got, m.Device.UserID)
			if m.Subject != subject || (v.title != "" && m.Title != v.title) {
				t.Errorf("%s says %q about %s", v.event, m.Title, m.Subject)
			}
		}
		if !slices.Equal(got, v.want) {
			t.Errorf("%s reaches %v, want %v", v.event, got, v.want)
		}
	}
	// A broken event is left out and does not stop the ones after it.
	if err := NewAnnouncer(plain, plain, plain, time.Now).Tell(ctx, id(7), Event{Type: "qms.issue.opened", Payload: []byte(`{"issue_id":"x"}`)}); err != nil {
		t.Error(err)
	}
}

func (w *world) WithinTenantTx(ctx context.Context, _ uuid.UUID, fn func(context.Context) error) error {
	return fn(ctx)
}

func (w *world) Claim(context.Context, time.Time, time.Time, int) ([]domain.Message, error) {
	return w.due, nil
}
func (w *world) Done(_ context.Context, ids []uuid.UUID) error { w.done = ids; return nil }
func (w *world) Retry(_ context.Context, id uuid.UUID, _ time.Time) error {
	w.retried = append(w.retried, id)
	return nil
}
func (w *world) Forget(_ context.Context, ids []uuid.UUID) error { w.forgotten = ids; return nil }
func (w *world) Expire(context.Context, time.Time) error         { return nil }

type byID map[uuid.UUID]error

func (s byID) Send(_ context.Context, m domain.Message) error { return s[m.ID] }

func TestDeliver(t *testing.T) {
	message := func(n byte, attempts int) domain.Message {
		return domain.Message{ID: id(n), Device: domain.Device{ID: id(n + 100)}, Attempts: attempts}
	}
	down := errors.New("down")
	w := &world{due: []domain.Message{message(1, 0), message(2, 0), message(3, 0), message(4, 0), message(5, domain.MaxAttempts-1)}}
	sent, err := NewCourier(w, w, byID{id(2): ErrGone, id(3): ErrRefused, id(4): down, id(5): down}, time.Now).Deliver(ctx, id(7))
	if err != nil || sent.Delivered != 1 || sent.Dropped != 3 || sent.Later != 1 {
		t.Fatalf("%+v, %v", sent, err)
	}
	if !slices.Equal(w.done, []uuid.UUID{id(1), id(3), id(5)}) || !slices.Equal(w.forgotten, []uuid.UUID{id(102)}) || !slices.Equal(w.retried, []uuid.UUID{id(4)}) {
		t.Errorf("done %v, forgotten %v, retried %v", w.done, w.forgotten, w.retried)
	}
}
