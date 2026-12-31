package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

const issueColumns = `id, tenant_id, title, title_ar, description, item, status, severity, triage_severity, source,
	sector_id, region_id, camp_id, tent_id, asset_id, place_code, reported_by, qr_label_id, task_id,
	category, classification_state, verify_attempts, verify_next_at,
	created_at, updated_at, acknowledged_at, resolved_at, closed_at, held_by_level`

// IssueRepository stores QMS issues.
type IssueRepository struct{ db *pg.DB }

func NewIssueRepository(db *pg.DB) *IssueRepository { return &IssueRepository{db: db} }

func (r *IssueRepository) Insert(ctx context.Context, issue *domain.Issue) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	// One report at a time per company, so that no two get the same number.
	if _, err := q.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('qms_issues.number:' || $1::text, 0))`, issue.TenantID); err != nil {
		return fmt.Errorf("lock qms issue number: %w", err)
	}
	err = q.QueryRow(ctx, `INSERT INTO qms_issues (`+issueColumns+`, number) VALUES (
		$1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,
		$18,$19,$20,$21,$22,$23,$24,$25,$26,$27,$28,$29,
		(SELECT coalesce(max(number), 0) + 1 FROM qms_issues WHERE tenant_id = $2)) RETURNING number`,
		issue.ID, issue.TenantID, issue.Title, issue.TitleAR, issue.Description, issue.Item, issue.Status, issue.Severity, issue.TriageSeverity, issue.Source,
		nullUUID(issue.Path.SectorID), nullUUID(issue.Path.RegionID), nullUUID(issue.Path.CampID), nullUUID(issue.Path.TentID),
		nullUUID(issue.AssetID), issue.PlaceCode, nullUUID(issue.ReportedBy), nullUUID(issue.QRLabelID), nullUUID(issue.TaskID),
		issue.Category, issue.Classification,
		issue.VerifyAttempts, issue.VerifyNextAt,
		issue.CreatedAt, issue.UpdatedAt, issue.AcknowledgedAt, issue.ResolvedAt, issue.ClosedAt, issue.HeldBy,
	).Scan(&issue.Number)
	if pg.IsUniqueViolation(err, "qms_issues_pkey") {
		return domain.ErrIssueExists
	}
	if err != nil {
		return fmt.Errorf("insert qms issue: %w", err)
	}
	if issue.Source == domain.SourceQRPublic {
		if err := insertReport(ctx, q, domain.Report{ID: issue.ID, TenantID: issue.TenantID, IssueID: issue.ID, LabelID: issue.QRLabelID, CreatedAt: issue.CreatedAt}); err != nil {
			return err
		}
	}
	return saveChildren(ctx, q, issue)
}

func insertReport(ctx context.Context, q pg.Querier, r domain.Report) error {
	_, err := q.Exec(ctx, `INSERT INTO qms_issue_reports (id, tenant_id, issue_id, qr_label_id, created_at) VALUES ($1,$2,$3,$4,$5)`,
		r.ID, r.TenantID, r.IssueID, r.LabelID, r.CreatedAt)
	if pg.IsUniqueViolation(err, "qms_issue_reports_pkey") {
		return domain.ErrIssueExists
	}
	if err != nil {
		return fmt.Errorf("insert qms report: %w", err)
	}
	return nil
}

// FindSame makes reports of the same problem wait for each other, so that two at
// the same moment do not open two issues.
func (r *IssueRepository) FindSame(ctx context.Context, like *domain.Issue) (*domain.Issue, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := q.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('qms_issues.same:' || $1::text || ':' || $2 || ':' || $3, 0))`,
		like.QRLabelID, like.Item, like.Title); err != nil {
		return nil, fmt.Errorf("lock qms report: %w", err)
	}
	return scanIssue(q.QueryRow(ctx, `SELECT `+issueColumns+`, number, report_count FROM qms_issues
		WHERE qr_label_id = $1 AND item = $2 AND title = $3 AND source = 'qr_public'
			AND status IN ('open', 'acknowledged', 'in_progress', 'blocked', 'suspicious')
		ORDER BY created_at DESC LIMIT 1 FOR UPDATE`, like.QRLabelID, like.Item, like.Title))
}

func (r *IssueRepository) AddReport(ctx context.Context, rep domain.Report) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	if err := insertReport(ctx, q, rep); err != nil {
		return err
	}
	if _, err := q.Exec(ctx, `UPDATE qms_issues SET report_count = report_count + 1, updated_at = greatest(updated_at, $2) WHERE id = $1`, rep.IssueID, rep.CreatedAt); err != nil {
		return fmt.Errorf("count qms report: %w", err)
	}
	return nil
}

func (r *IssueRepository) FindReport(ctx context.Context, id uuid.UUID) (domain.Report, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return domain.Report{}, err
	}
	var x domain.Report
	err = q.QueryRow(ctx, `SELECT id, tenant_id, issue_id, qr_label_id, created_at FROM qms_issue_reports WHERE id = $1`, id).
		Scan(&x.ID, &x.TenantID, &x.IssueID, &x.LabelID, &x.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Report{}, domain.ErrIssueNotFound
	}
	if err != nil {
		return domain.Report{}, fmt.Errorf("find qms report: %w", err)
	}
	return x, nil
}

func (r *IssueRepository) DropReport(ctx context.Context, rep domain.Report) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	tag, err := q.Exec(ctx, `DELETE FROM qms_issue_reports WHERE id = $1`, rep.ID)
	if err == nil && tag.RowsAffected() > 0 {
		_, err = q.Exec(ctx, `UPDATE qms_issues SET report_count = report_count - 1, updated_at = now() WHERE id = $1`, rep.IssueID)
	}
	if err != nil {
		return fmt.Errorf("drop qms report: %w", err)
	}
	return nil
}

func (r *IssueRepository) CountPublic(ctx context.Context, campID uuid.UUID, since time.Time) (camp, company int, err error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return 0, 0, err
	}
	// The same condition as the index qms_issues_public_recent_idx.
	err = q.QueryRow(ctx, `SELECT count(*) FILTER (WHERE camp_id = $1), count(*) FROM qms_issues
		WHERE created_at > $2 AND source = 'qr_public' AND severity <> 'critical' AND status NOT IN ('pending_verification', 'suspicious')`,
		nullUUID(campID), since).Scan(&camp, &company)
	if err != nil {
		return 0, 0, fmt.Errorf("count public qms issues: %w", err)
	}
	return camp, company, nil
}

// Pressure is what the alarms look at: the public reports since then, how many
// suspicious ones wait, and since when the oldest unchecked picture is due.
func (r *IssueRepository) Pressure(ctx context.Context, since time.Time) (reports, suspicious int, oldest *time.Time, err error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return 0, 0, nil, err
	}
	err = q.QueryRow(ctx, `SELECT (SELECT count(*) FROM qms_issue_reports WHERE created_at > $1),
		(SELECT count(*) FROM qms_issues WHERE status = 'suspicious'),
		(SELECT min(created_at) FROM qms_issues WHERE status = 'pending_verification')`, since).Scan(&reports, &suspicious, &oldest)
	if err != nil {
		return 0, 0, nil, fmt.Errorf("pressure of public reports: %w", err)
	}
	return reports, suspicious, oldest, nil
}

// saveChildren adds what is new to the issue. Nothing of it is ever changed or taken away.
func saveChildren(ctx context.Context, q pg.Querier, issue *domain.Issue) error {
	for _, a := range issue.Attachments {
		if _, err := q.Exec(ctx, `INSERT INTO qms_issue_attachments
			(id, tenant_id, issue_id, object_key, content_type, uploaded_by, created_at, round)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT (id) DO NOTHING`,
			a.ID, issue.TenantID, issue.ID, a.ObjectKey, a.ContentType, nullUUID(a.UploadedBy), a.CreatedAt, a.Round); err != nil {
			return fmt.Errorf("insert qms attachment: %w", err)
		}
	}
	for _, rec := range issue.Recipients {
		if _, err := q.Exec(ctx, `INSERT INTO qms_issue_recipients (issue_id, tenant_id, user_id, kind, created_at)
			VALUES ($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, issue.ID, issue.TenantID, rec.UserID, rec.Kind, rec.CreatedAt); err != nil {
			return fmt.Errorf("insert qms recipient: %w", err)
		}
	}
	for _, e := range issue.Log {
		if _, err := q.Exec(ctx, `INSERT INTO qms_issue_log (id, tenant_id, issue_id, action, actor_id, actor_level, round, note, created_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT (id) DO NOTHING`,
			e.ID, issue.TenantID, issue.ID, e.Action, e.ActorID, e.ActorLevel, e.Round, e.Note, e.CreatedAt); err != nil {
			return fmt.Errorf("insert qms log: %w", err)
		}
	}
	return nil
}

func (r *IssueRepository) Update(ctx context.Context, issue *domain.Issue) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, `UPDATE qms_issues SET
			status=$2, triage_severity=$3, category=$4, classification_state=$5,
			verify_attempts=$6, verify_next_at=$7,
			updated_at=$8, acknowledged_at=$9, resolved_at=$10, closed_at=$11, task_id=$12, held_by_level=$13
		WHERE id=$1`,
		issue.ID, issue.Status, issue.TriageSeverity, issue.Category, issue.Classification,
		issue.VerifyAttempts, issue.VerifyNextAt,
		issue.UpdatedAt, issue.AcknowledgedAt, issue.ResolvedAt, issue.ClosedAt, nullUUID(issue.TaskID), issue.HeldBy)
	if err != nil {
		return fmt.Errorf("update qms issue: %w", err)
	}
	return saveChildren(ctx, q, issue)
}

// Delete removes the issue with its attachments and recipients.
func (r *IssueRepository) Delete(ctx context.Context, id uuid.UUID) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	if _, err = q.Exec(ctx, `DELETE FROM qms_issues WHERE id=$1`, id); err != nil {
		return fmt.Errorf("delete qms issue: %w", err)
	}
	return nil
}

// ReplaceObjectKey updates one attachment after quarantine promotion.
func (r *IssueRepository) ReplaceObjectKey(ctx context.Context, attachmentID uuid.UUID, objectKey, contentType string) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, `UPDATE qms_issue_attachments SET object_key=$2, content_type=$3 WHERE id=$1`,
		attachmentID, objectKey, contentType)
	if err != nil {
		return fmt.Errorf("replace attachment key: %w", err)
	}
	return nil
}

// ListPendingVerification returns public issues whose quarantine check is due.
func (r *IssueRepository) ListPendingVerification(ctx context.Context, now time.Time, limit int) ([]*domain.Issue, error) {
	if limit <= 0 {
		limit = 50
	}
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT `+issueColumns+`, number, report_count FROM qms_issues
		WHERE status=$1 AND (verify_next_at IS NULL OR verify_next_at <= $2)
		ORDER BY created_at ASC, id ASC LIMIT $3`,
		domain.StatusPendingVerification, now.UTC(), limit)
	if err != nil {
		return nil, fmt.Errorf("list pending verification: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (*domain.Issue, error) { return scanIssue(row) })
	if err != nil {
		return nil, err
	}
	// Only now: the connection takes one query at a time.
	return out, loadChildren(ctx, q, out...)
}

func (r *IssueRepository) FindByID(ctx context.Context, id uuid.UUID) (*domain.Issue, error) {
	return r.find(ctx, id, "")
}

func (r *IssueRepository) LockByID(ctx context.Context, id uuid.UUID) (*domain.Issue, error) {
	return r.find(ctx, id, " FOR UPDATE")
}

func (r *IssueRepository) find(ctx context.Context, id uuid.UUID, lock string) (*domain.Issue, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	issue, err := scanIssue(q.QueryRow(ctx, `SELECT `+issueColumns+`, number, report_count FROM qms_issues WHERE id=$1`+lock, id))
	if err != nil {
		return nil, err
	}
	return issue, loadChildren(ctx, q, issue)
}

func (r *IssueRepository) List(ctx context.Context, f app.IssueFilter) ([]*domain.Issue, uuid.UUID, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, uuid.Nil, err
	}
	args := []any{}
	where := "WHERE true"
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	if f.Status != "" {
		where += " AND i.status = " + arg(f.Status)
	} else {
		// They wait apart, and are shown only to those who ask for them.
		where += " AND i.status <> 'suspicious'"
	}
	if f.Classification != "" {
		where += " AND i.classification_state = " + arg(f.Classification)
	}
	if f.Category != "" {
		where += " AND i.category = " + arg(f.Category)
	}
	if f.ReportedBy != uuid.Nil {
		where += " AND i.reported_by = " + arg(f.ReportedBy)
	}
	if f.CampID != uuid.Nil {
		where += " AND i.camp_id = " + arg(f.CampID)
	}
	if !f.ChangedSince.IsZero() {
		where += " AND i.updated_at >= " + arg(f.ChangedSince.UTC())
	}
	if f.InboxFor != uuid.Nil {
		where += " AND EXISTS (SELECT 1 FROM qms_issue_recipients r WHERE r.issue_id = i.id AND r.user_id = " + arg(f.InboxFor) + ")"
	}
	if f.After != uuid.Nil {
		// Ids of public reports are made on the phone, so only the time puts them in order.
		where += " AND (i.created_at, i.id) < (SELECT p.created_at, p.id FROM qms_issues p WHERE p.id = " + arg(f.After) + ")"
	}
	limit := f.Limit
	if limit <= 0 {
		limit = app.DefaultPageSize
	}
	rows, err := q.Query(ctx, `SELECT `+issueColumns+`, number, report_count FROM qms_issues i `+where+`
		ORDER BY i.created_at DESC, i.id DESC LIMIT `+arg(limit+1), args...)
	if err != nil {
		return nil, uuid.Nil, fmt.Errorf("list qms issues: %w", err)
	}
	found, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (*domain.Issue, error) { return scanIssue(row) })
	if err != nil {
		return nil, uuid.Nil, err
	}
	next := uuid.Nil
	if len(found) > limit {
		found = found[:limit]
		next = found[limit-1].ID
	}
	// A page may hold fewer than its limit when some of it is outside the caller's part of the organization.
	out := found[:0]
	for _, iss := range found {
		if f.Visible.Empty() || f.InboxFor != uuid.Nil || f.ReportedBy != uuid.Nil || f.Visible.Covers(iss.Path) {
			out = append(out, iss)
		}
	}
	return out, next, loadChildren(ctx, q, out...)
}

// loadChildren fills in what belongs to the issues, with one question for all of them.
func loadChildren(ctx context.Context, q pg.Querier, issues ...*domain.Issue) error {
	if len(issues) == 0 {
		return nil
	}
	ids, byID := make([]uuid.UUID, 0, len(issues)), make(map[uuid.UUID]*domain.Issue, len(issues))
	for _, iss := range issues {
		ids = append(ids, iss.ID)
		byID[iss.ID] = iss
	}
	var id uuid.UUID
	each := func(what, query string, dest []any, add func(*domain.Issue)) error {
		rows, err := q.Query(ctx, query, ids)
		if err == nil {
			_, err = pgx.ForEachRow(rows, append([]any{&id}, dest...), func() error { add(byID[id]); return nil })
		}
		if err != nil {
			return fmt.Errorf("list qms issue %s: %w", what, err)
		}
		return nil
	}

	var a domain.Attachment
	var uploadedBy *uuid.UUID
	if err := each("attachments", `SELECT issue_id, id, tenant_id, object_key, content_type, uploaded_by, created_at, round
		FROM qms_issue_attachments WHERE issue_id = ANY($1) ORDER BY created_at, id`,
		[]any{&a.ID, &a.TenantID, &a.ObjectKey, &a.ContentType, &uploadedBy, &a.CreatedAt, &a.Round},
		func(iss *domain.Issue) {
			a.IssueID, a.UploadedBy, a.CreatedAt = iss.ID, deref(uploadedBy), a.CreatedAt.UTC()
			iss.Attachments = append(iss.Attachments, a)
		}); err != nil {
		return err
	}
	var rec domain.Recipient
	if err := each("recipients", `SELECT issue_id, user_id, kind, created_at FROM qms_issue_recipients
		WHERE issue_id = ANY($1) ORDER BY created_at, user_id`,
		[]any{&rec.UserID, &rec.Kind, &rec.CreatedAt},
		func(iss *domain.Issue) {
			rec.CreatedAt = rec.CreatedAt.UTC()
			iss.Recipients = append(iss.Recipients, rec)
		}); err != nil {
		return err
	}
	var e domain.LogEntry
	if err := each("log", `SELECT l.issue_id, l.id, l.action, l.actor_id, u.full_name, l.actor_level, l.round, l.note, l.created_at
		FROM qms_issue_log l JOIN users u ON u.id = l.actor_id
		WHERE l.issue_id = ANY($1) ORDER BY l.created_at, l.id`,
		[]any{&e.ID, &e.Action, &e.ActorID, &e.ActorName, &e.ActorLevel, &e.Round, &e.Note, &e.CreatedAt},
		func(iss *domain.Issue) {
			e.CreatedAt = e.CreatedAt.UTC()
			iss.Log = append(iss.Log, e)
		}); err != nil {
		return err
	}
	var region, country, camp string
	var tent int
	if err := each("places", `SELECT i.id, coalesce(r.name, ''), coalesce(r.country_code, ''), coalesce(c.name, ''), coalesce(t.number, 0)
		FROM qms_issues i LEFT JOIN regions r ON r.id = i.region_id LEFT JOIN camps c ON c.id = i.camp_id LEFT JOIN tents t ON t.id = i.tent_id
		WHERE i.id = ANY($1)`, []any{&region, &country, &camp, &tent},
		func(iss *domain.Issue) {
			iss.RegionName, iss.CountryCode, iss.CampName, iss.TentNumber = region, country, camp, tent
		}); err != nil {
		return err
	}
	var firm domain.Contractor
	return each("contractors", `SELECT i.id, c.id, c.name, coalesce(p.contact_phone, '')
		FROM qms_issues i JOIN tent_components tc ON tc.tenant_id = i.tenant_id AND tc.tent_id = i.tent_id AND tc.component = tent_component_of(i.item)
			JOIN contractors c ON c.tenant_id = tc.tenant_id AND c.id = tc.contractor_id
			LEFT JOIN contractor_profiles p ON p.tenant_id = c.tenant_id AND p.contractor_id = c.id
		WHERE i.id = ANY($1)`, []any{&firm.ID, &firm.Name, &firm.Phone},
		func(iss *domain.Issue) { f := firm; iss.Contractor = &f })
}

type scannable interface{ Scan(dest ...any) error }

func scanIssue(row scannable) (*domain.Issue, error) {
	var (
		iss                                     domain.Issue
		sector, region, camp, tent, asset, task *uuid.UUID
		reporter, label                         *uuid.UUID
		verifyNext                              *time.Time
		ack, resolved, closed                   *time.Time
	)
	err := row.Scan(
		&iss.ID, &iss.TenantID, &iss.Title, &iss.TitleAR, &iss.Description, &iss.Item, &iss.Status, &iss.Severity, &iss.TriageSeverity, &iss.Source,
		&sector, &region, &camp, &tent, &asset, &iss.PlaceCode, &reporter, &label, &task,
		&iss.Category, &iss.Classification,
		&iss.VerifyAttempts, &verifyNext,
		&iss.CreatedAt, &iss.UpdatedAt, &ack, &resolved, &closed, &iss.HeldBy, &iss.Number, &iss.Reports,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrIssueNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scan qms issue: %w", err)
	}
	iss.Path = scope.Path{
		SectorID: deref(sector), RegionID: deref(region), CampID: deref(camp), TentID: deref(tent),
	}
	iss.AssetID = deref(asset)
	iss.ReportedBy = deref(reporter)
	iss.QRLabelID = deref(label)
	iss.TaskID = deref(task)
	iss.AcknowledgedAt, iss.ResolvedAt, iss.ClosedAt = ack, resolved, closed
	iss.CreatedAt, iss.UpdatedAt = iss.CreatedAt.UTC(), iss.UpdatedAt.UTC()
	iss.VerifyNextAt = utcPtr(verifyNext)
	return &iss, nil
}

func utcPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

func nullUUID(id uuid.UUID) any {
	if id == uuid.Nil {
		return nil
	}
	return id
}

func deref(id *uuid.UUID) uuid.UUID {
	if id == nil {
		return uuid.Nil
	}
	return *id
}
