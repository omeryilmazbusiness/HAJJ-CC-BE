package postgres

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/domain"
)

// ClassificationLog is the append-only qms_issue_classifications table.
type ClassificationLog struct{ db *pg.DB }

func NewClassificationLog(db *pg.DB) *ClassificationLog { return &ClassificationLog{db: db} }

func (l *ClassificationLog) Append(ctx context.Context, rec domain.ClassificationRecord) error {
	q, err := l.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, `INSERT INTO qms_issue_classifications
		(id, tenant_id, issue_id, source, category, severity, note, actor_id, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		rec.ID, rec.TenantID, rec.IssueID, rec.Source, rec.Category, rec.Severity,
		rec.Note, rec.ActorID, rec.CreatedAt.UTC())
	if err != nil {
		return fmt.Errorf("append classification: %w", err)
	}
	return nil
}

func (l *ClassificationLog) List(ctx context.Context, issueID uuid.UUID) ([]domain.ClassificationRecord, error) {
	q, err := l.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT id, tenant_id, issue_id, source, category, severity, note, actor_id, created_at
		FROM qms_issue_classifications WHERE issue_id=$1 ORDER BY created_at, id`, issueID)
	if err != nil {
		return nil, fmt.Errorf("list classifications: %w", err)
	}
	defer rows.Close()
	var out []domain.ClassificationRecord
	for rows.Next() {
		var rec domain.ClassificationRecord
		if err := rows.Scan(&rec.ID, &rec.TenantID, &rec.IssueID, &rec.Source, &rec.Category,
			&rec.Severity, &rec.Note, &rec.ActorID, &rec.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}
