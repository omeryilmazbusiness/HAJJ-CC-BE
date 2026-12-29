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
	created_at, updated_at, acknowledged_at, resolved_at, closed_at`

// IssueRepository stores QMS issues.
type IssueRepository struct{ db *pg.DB }

func NewIssueRepository(db *pg.DB) *IssueRepository { return &IssueRepository{db: db} }

func (r *IssueRepository) Insert(ctx context.Context, issue *domain.Issue) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, `INSERT INTO qms_issues (`+issueColumns+`) VALUES (
		$1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,
		$18,$19,$20,$21,$22,$23,$24,$25,$26,$27,$28)`,
		issue.ID, issue.TenantID, issue.Title, issue.TitleAR, issue.Description, issue.Item, issue.Status, issue.Severity, issue.TriageSeverity, issue.Source,
		nullUUID(issue.Path.SectorID), nullUUID(issue.Path.RegionID), nullUUID(issue.Path.CampID), nullUUID(issue.Path.TentID),
		nullUUID(issue.AssetID), issue.PlaceCode, nullUUID(issue.ReportedBy), nullUUID(issue.QRLabelID), nullUUID(issue.TaskID),
		issue.Category, issue.Classification,
		issue.VerifyAttempts, issue.VerifyNextAt,
		issue.CreatedAt, issue.UpdatedAt, issue.AcknowledgedAt, issue.ResolvedAt, issue.ClosedAt,
	)
	if pg.IsUniqueViolation(err, "qms_issues_pkey") {
		return domain.ErrIssueExists
	}
	if err != nil {
		return fmt.Errorf("insert qms issue: %w", err)
	}
	for _, a := range issue.Attachments {
		_, err = q.Exec(ctx, `INSERT INTO qms_issue_attachments
			(id, tenant_id, issue_id, object_key, content_type, uploaded_by, created_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7)`,
			a.ID, issue.TenantID, issue.ID, a.ObjectKey, a.ContentType, nullUUID(a.UploadedBy), a.CreatedAt)
		if err != nil {
			return fmt.Errorf("insert qms attachment: %w", err)
		}
	}
	for _, rec := range issue.Recipients {
		_, err = q.Exec(ctx, `INSERT INTO qms_issue_recipients (issue_id, tenant_id, user_id, kind, created_at)
			VALUES ($1,$2,$3,$4,$5)`, issue.ID, issue.TenantID, rec.UserID, rec.Kind, rec.CreatedAt)
		if err != nil {
			return fmt.Errorf("insert qms recipient: %w", err)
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
			updated_at=$8, acknowledged_at=$9, resolved_at=$10, closed_at=$11, task_id=$12
		WHERE id=$1`,
		issue.ID, issue.Status, issue.TriageSeverity, issue.Category, issue.Classification,
		issue.VerifyAttempts, issue.VerifyNextAt,
		issue.UpdatedAt, issue.AcknowledgedAt, issue.ResolvedAt, issue.ClosedAt, nullUUID(issue.TaskID))
	if err != nil {
		return fmt.Errorf("update qms issue: %w", err)
	}
	return nil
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
	rows, err := q.Query(ctx, `SELECT `+issueColumns+` FROM qms_issues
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
	for _, iss := range out {
		if err := r.loadChildren(ctx, q, iss); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (r *IssueRepository) FindByID(ctx context.Context, id uuid.UUID) (*domain.Issue, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	issue, err := scanIssue(q.QueryRow(ctx, `SELECT `+issueColumns+` FROM qms_issues WHERE id=$1`, id))
	if err != nil {
		return nil, err
	}
	if err := r.loadChildren(ctx, q, issue); err != nil {
		return nil, err
	}
	return issue, nil
}

func (r *IssueRepository) List(ctx context.Context, f app.IssueFilter) ([]*domain.Issue, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	args := []any{}
	where := "WHERE true"
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	if f.Status != "" {
		where += " AND i.status = " + arg(f.Status)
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
	if f.InboxFor != uuid.Nil {
		where += " AND EXISTS (SELECT 1 FROM qms_issue_recipients r WHERE r.issue_id = i.id AND r.user_id = " + arg(f.InboxFor) + ")"
	}
	if f.After != uuid.Nil {
		where += " AND i.id < " + arg(f.After)
	}
	limit := f.Limit
	if limit <= 0 {
		limit = app.DefaultPageSize
	}
	rows, err := q.Query(ctx, `SELECT `+issueColumns+` FROM qms_issues i `+where+`
		ORDER BY i.created_at DESC, i.id DESC LIMIT `+arg(limit), args...)
	if err != nil {
		return nil, fmt.Errorf("list qms issues: %w", err)
	}
	defer rows.Close()
	var out []*domain.Issue
	for rows.Next() {
		iss, err := scanIssue(rows)
		if err != nil {
			return nil, err
		}
		if !f.Visible.Empty() && f.InboxFor == uuid.Nil && f.ReportedBy == uuid.Nil {
			if !f.Visible.Covers(iss.Path) {
				continue
			}
		}
		out = append(out, iss)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, iss := range out {
		if err := r.loadChildren(ctx, q, iss); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (r *IssueRepository) loadChildren(ctx context.Context, q pg.Querier, issue *domain.Issue) error {
	rows, err := q.Query(ctx, `SELECT id, tenant_id, issue_id, object_key, content_type, uploaded_by, created_at
		FROM qms_issue_attachments WHERE issue_id=$1 ORDER BY created_at, id`, issue.ID)
	if err != nil {
		return fmt.Errorf("list attachments: %w", err)
	}
	issue.Attachments, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.Attachment, error) {
		var a domain.Attachment
		var uploadedBy *uuid.UUID
		err := row.Scan(&a.ID, &a.TenantID, &a.IssueID, &a.ObjectKey, &a.ContentType, &uploadedBy, &a.CreatedAt)
		a.UploadedBy = deref(uploadedBy)
		a.CreatedAt = a.CreatedAt.UTC()
		return a, err
	})
	if err != nil {
		return err
	}
	rows, err = q.Query(ctx, `SELECT user_id, kind, created_at FROM qms_issue_recipients WHERE issue_id=$1`, issue.ID)
	if err != nil {
		return fmt.Errorf("list recipients: %w", err)
	}
	issue.Recipients, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.Recipient, error) {
		var rec domain.Recipient
		err := row.Scan(&rec.UserID, &rec.Kind, &rec.CreatedAt)
		rec.CreatedAt = rec.CreatedAt.UTC()
		return rec, err
	})
	return err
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
		&iss.CreatedAt, &iss.UpdatedAt, &ack, &resolved, &closed,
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
