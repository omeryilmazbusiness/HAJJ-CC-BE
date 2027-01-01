package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/notify/app"
)

// one reads a single row; false when there is none.
func (s *Store) one(ctx context.Context, what, query string, args []any, into ...any) (bool, error) {
	q, err := s.db.TenantQuerier(ctx)
	if err != nil {
		return false, err
	}
	err = q.QueryRow(ctx, query, args...).Scan(into...)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read %s for a message: %w", what, err)
	}
	return true, nil
}

const nobody = "'00000000-0000-0000-0000-000000000000'::uuid"

func (s *Store) Issue(ctx context.Context, id uuid.UUID) (app.IssueFacts, bool, error) {
	var f app.IssueFacts
	recipients := func(kind string) string {
		return `ARRAY(SELECT x.user_id FROM qms_issue_recipients x WHERE x.issue_id = i.id AND x.kind = ` + kind + `)`
	}
	ok, err := s.one(ctx, "issue", `
		SELECT i.title, i.title_ar, coalesce(nullif(i.triage_severity, ''), i.severity),
		       coalesce(r.name, ''), coalesce(c.name, ''), coalesce(t.number, 0),
		       i.status NOT IN ('resolved', 'closed', 'rejected', 'pending_verification', 'suspicious'),
		       coalesce(i.reported_by, `+nobody+`),
		       `+recipients(`'manager'`)+`, `+recipients(`'region_supervisor'`)+`,
		       `+recipients(`CASE i.held_by_level WHEN 30 THEN 'region_supervisor' WHEN 20 THEN 'sector_gm' WHEN 10 THEN 'gpm' END`)+`,
		       coalesce((SELECT l.actor_id FROM qms_issue_log l WHERE l.issue_id = i.id AND l.action = 'submitted'
		                 ORDER BY l.created_at DESC, l.id DESC LIMIT 1), `+nobody+`),
		       coalesce((SELECT l.note FROM qms_issue_log l WHERE l.issue_id = i.id
		                 ORDER BY l.created_at DESC, l.id DESC LIMIT 1), '')
		FROM qms_issues i LEFT JOIN regions r ON r.id = i.region_id LEFT JOIN camps c ON c.id = i.camp_id
			LEFT JOIN tents t ON t.id = i.tent_id
		WHERE i.id = $1`, []any{id},
		&f.Title, &f.TitleAR, &f.Severity, &f.Place.Region, &f.Place.Camp, &f.Place.Tent, &f.Open,
		&f.Reporter, &f.Managers, &f.Supervisors, &f.Holders, &f.LastSubmitter, &f.LastNote)
	return f, ok, err
}

// Task reads a task, and the place of it that unitID names, if any.
func (s *Store) Task(ctx context.Context, id, unitID uuid.UUID) (app.TaskFacts, bool, error) {
	var f app.TaskFacts
	ok, err := s.one(ctx, "task", `
		SELECT k.title, k.priority IN ('high', 'urgent'), coalesce(k.assignee_id, `+nobody+`),
		       coalesce(r.name, ''), coalesce(c.name, ''), coalesce(t.number, 0), coalesce(u.return_note, ''),
		       ARRAY(SELECT DISTINCT e.uploaded_by FROM task_evidence e JOIN task_units eu ON eu.id = e.unit_id
		             WHERE e.task_id = k.id AND (u.id IS NULL OR e.unit_id = u.id)
		               -- Work that has just come back was done before that.
		               AND (eu.returned_at IS NULL OR eu.return_note <> '' OR e.created_at > eu.returned_at))
		FROM tasks k LEFT JOIN task_units u ON u.task_id = k.id AND u.id = $2
			LEFT JOIN regions r ON r.id = coalesce(u.region_id, k.region_id)
			LEFT JOIN camps c ON c.id = coalesce(u.camp_id, k.camp_id)
			LEFT JOIN tents t ON t.id = coalesce(u.tent_id, k.tent_id)
		WHERE k.id = $1 AND k.status <> 'cancelled'`, []any{id, unitID},
		&f.Title, &f.Urgent, &f.Assignee, &f.Place.Region, &f.Place.Camp, &f.Place.Tent, &f.ReturnNote, &f.Doers)
	return f, ok, err
}

func (s *Store) Announcement(ctx context.Context, id uuid.UUID) (app.NewsFacts, bool, error) {
	var f app.NewsFacts
	ok, err := s.one(ctx, "announcement", `
		SELECT a.title, a.body, a.priority = 'urgent', a.created_by,
		       ARRAY(SELECT r.user_id FROM announcement_recipients r WHERE r.announcement_id = a.id AND r.acknowledged_at IS NULL)
		FROM announcements a WHERE a.id = $1 AND a.status = 'published'`, []any{id},
		&f.Title, &f.Body, &f.Urgent, &f.Author, &f.Readers)
	return f, ok, err
}
