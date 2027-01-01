package app

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/notify/domain"
)

// Event is something that happened, as a module told it.
type Event struct {
	Type    string
	Payload json.RawMessage
}

// IssueFacts is what is needed to tell people about an issue.
type IssueFacts struct {
	Title, TitleAR, Severity string
	Place                    domain.Place
	Open                     bool // false once it was solved or rejected
	Reporter                 uuid.UUID
	// Managers and Supervisors got the report; Holders are those whom a
	// blocked issue waits for.
	Managers, Supervisors, Holders []uuid.UUID
	// LastSubmitter sent the work in last.
	LastSubmitter uuid.UUID
	LastNote      string
}

// TaskFacts is what is needed to tell people about a task or one place of it.
type TaskFacts struct {
	Title    string
	Urgent   bool
	Place    domain.Place
	Assignee uuid.UUID
	// Doers added the proof of the work since it last came back.
	Doers      []uuid.UUID
	ReturnNote string
}

// NewsFacts is a published announcement.
type NewsFacts struct {
	Title, Body string
	Urgent      bool
	Author      uuid.UUID
	Readers     []uuid.UUID
}

type facts interface {
	// Each answers false when it is not there any more.
	Issue(ctx context.Context, id uuid.UUID) (IssueFacts, bool, error)
	Task(ctx context.Context, id, unitID uuid.UUID) (TaskFacts, bool, error)
	Announcement(ctx context.Context, id uuid.UUID) (NewsFacts, bool, error)
}

// Superiors tells who is next above somebody, leaving out levels nobody holds.
type Superiors interface {
	NextAbove(ctx context.Context, userID uuid.UUID) ([]uuid.UUID, error)
}

type messageStore interface {
	// DevicesOf returns the phones that these people are signed in on.
	DevicesOf(ctx context.Context, userIDs []uuid.UUID, now time.Time) ([]domain.Device, error)
	Queue(ctx context.Context, tenantID uuid.UUID, messages []domain.Message) error
}

// Announcer works out who should hear of an event, and puts it in words.
type Announcer struct {
	facts facts
	above Superiors
	store messageStore
	now   func() time.Time
}

func NewAnnouncer(f facts, above Superiors, store messageStore, now func() time.Time) *Announcer {
	return &Announcer{facts: f, above: above, store: store, now: now}
}

// Tell queues the messages about an event. It runs in the transaction that
// marks the event as done, so that nobody is told twice or never.
func (a *Announcer) Tell(ctx context.Context, tenantID uuid.UUID, e Event) error {
	notice, by, err := a.notice(ctx, e)
	if err != nil || notice.Kind == "" {
		return err
	}
	to := others(notice.To, by)
	if len(to) == 0 {
		return nil
	}
	now := a.now().UTC()
	devices, err := a.store.DevicesOf(ctx, to, now)
	if err != nil || len(devices) == 0 {
		return err
	}
	messages := make([]domain.Message, 0, len(devices))
	for _, d := range devices {
		id, err := uuid.NewV7()
		if err != nil {
			return err
		}
		title, body := notice.Words(d.Language)
		messages = append(messages, domain.Message{
			ID: id, Device: d, Title: title, Body: body,
			About: notice.About, Subject: notice.Subject, Urgent: notice.Urgent, CreatedAt: now,
		})
	}
	return a.store.Queue(ctx, tenantID, messages)
}

// notice works out what there is to say, and who did it. An event that
// nobody needs to hear of has no kind.
func (a *Announcer) notice(ctx context.Context, e Event) (domain.Notice, uuid.UUID, error) {
	var p struct {
		IssueID        uuid.UUID `json:"issue_id"`
		TaskID         uuid.UUID `json:"task_id"`
		UnitID         uuid.UUID `json:"unit_id"`
		AnnouncementID uuid.UUID `json:"announcement_id"`
		By             uuid.UUID `json:"by"`
		ReportedBy     uuid.UUID `json:"reported_by"`
	}
	if err := json.Unmarshal(e.Payload, &p); err != nil {
		// Nothing would be better the next time.
		return domain.Notice{}, uuid.Nil, nil //nolint:nilerr
	}
	var (
		n   domain.Notice
		err error
	)
	switch {
	case p.IssueID != uuid.Nil:
		if p.By == uuid.Nil {
			p.By = p.ReportedBy
		}
		n, err = a.aboutIssue(ctx, e.Type, p.IssueID)
	case p.TaskID != uuid.Nil:
		n, err = a.aboutTask(ctx, e.Type, p.TaskID, p.UnitID)
	case p.AnnouncementID != uuid.Nil && e.Type == "announcement.published":
		news, ok, ferr := a.facts.Announcement(ctx, p.AnnouncementID)
		if ferr != nil || !ok {
			return n, p.By, ferr
		}
		p.By = news.Author
		n = domain.Notice{
			Kind: domain.NewsNormal, About: domain.AboutAnnouncement, Subject: p.AnnouncementID,
			What: news.Title, Note: news.Body, Urgent: news.Urgent, To: news.Readers,
		}
		if news.Urgent {
			n.Kind = domain.NewsUrgent
		}
	}
	return n, p.By, err
}

func (a *Announcer) aboutIssue(ctx context.Context, event string, id uuid.UUID) (domain.Notice, error) {
	switch event {
	case "qms.issue.opened", "qms.issue.blocked", "qms.issue.returned", "qms.issue.closed", "qms.issue.rejected":
	default:
		return domain.Notice{}, nil
	}
	i, ok, err := a.facts.Issue(ctx, id)
	if err != nil || !ok {
		return domain.Notice{}, err
	}
	n := domain.Notice{
		About: domain.AboutIssue, Subject: id, What: i.Title, WhatAR: i.TitleAR, Place: i.Place,
		Urgent: i.Severity == "critical" || i.Severity == "high",
	}
	switch event {
	case "qms.issue.opened":
		if !i.Open {
			return domain.Notice{}, nil
		}
		// The camp manager takes care of it. The supervisor hears of it when
		// there is none, and when it is dangerous.
		n.Kind, n.To = domain.IssueNew, i.Managers
		if len(i.Managers) == 0 || i.Severity == "critical" {
			n.To = append(n.To, i.Supervisors...)
		}
	case "qms.issue.blocked":
		n.Kind, n.To, n.Note = domain.IssueUp, i.Holders, i.LastNote
	case "qms.issue.returned":
		n.Kind, n.To, n.Note = domain.IssueBack, append(i.Managers, i.LastSubmitter), i.LastNote
	case "qms.issue.closed":
		n.Kind, n.To, n.Urgent = domain.IssueSolved, []uuid.UUID{i.Reporter, i.LastSubmitter}, false
	case "qms.issue.rejected":
		n.Kind, n.To, n.Urgent = domain.IssueDeclined, []uuid.UUID{i.Reporter}, false
	}
	return n, nil
}

func (a *Announcer) aboutTask(ctx context.Context, event string, id, unitID uuid.UUID) (domain.Notice, error) {
	kind, ok := map[string]string{
		"task.created": domain.TaskNew, "task.assigned": domain.TaskNew,
		"task.ready_to_test": domain.WorkCheck, "task.returned": domain.TaskBack, "task.completed": domain.TaskDone,
		"task.sla_warned": domain.TaskSoon, "task.sla_breached": domain.TaskLate,
	}[event]
	if !ok {
		return domain.Notice{}, nil
	}
	t, found, err := a.facts.Task(ctx, id, unitID)
	if err != nil || !found {
		return domain.Notice{}, err
	}
	n := domain.Notice{
		Kind: kind, About: domain.AboutTask, Subject: id, What: t.Title, Place: t.Place, Urgent: t.Urgent,
		To: []uuid.UUID{t.Assignee},
	}
	doers := t.Doers
	if len(doers) == 0 {
		doers = []uuid.UUID{t.Assignee}
	}
	above := func() error {
		for _, who := range doers {
			if who == uuid.Nil {
				continue
			}
			ids, err := a.above.NextAbove(ctx, who)
			if err != nil {
				return err
			}
			n.To = append(n.To, ids...)
		}
		return nil
	}
	switch kind {
	case domain.WorkCheck:
		n.To = nil
		return n, above()
	case domain.TaskBack:
		n.To, n.Note, n.Urgent = append(n.To, doers...), t.ReturnNote, true
	case domain.TaskDone:
		n.To, n.Urgent = append(n.To, doers...), false
	case domain.TaskLate:
		n.Urgent = true
		return n, above()
	}
	return n, nil
}

// others leaves out who did it, doubles and nobody.
func others(ids []uuid.UUID, by uuid.UUID) []uuid.UUID {
	out := make([]uuid.UUID, 0, len(ids))
	seen := map[uuid.UUID]bool{uuid.Nil: true, by: true}
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}
