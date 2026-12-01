package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/work/domain"
)

const outboxColumns = "id, tenant_id, event_type, payload, created_at, processed_at"

// OutboxRepository stores transactional outbox events.
type OutboxRepository struct {
	db *pg.DB
}

func NewOutboxRepository(db *pg.DB) *OutboxRepository { return &OutboxRepository{db: db} }

func (r *OutboxRepository) Insert(ctx context.Context, e *domain.OutboxEvent) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, "INSERT INTO outbox_events ("+outboxColumns+") VALUES ($1,$2,$3,$4,$5,$6)",
		e.ID, e.TenantID, e.EventType, e.Payload, e.CreatedAt, nullTime(e.ProcessedAt))
	if err != nil {
		return fmt.Errorf("insert outbox event: %w", err)
	}
	return nil
}

func (r *OutboxRepository) ListPending(ctx context.Context, limit int) ([]*domain.OutboxEvent, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `
		SELECT `+outboxColumns+` FROM outbox_events
		WHERE processed_at IS NULL
		ORDER BY created_at, id
		LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("list pending outbox: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (*domain.OutboxEvent, error) {
		return scanOutbox(row)
	})
	if err != nil {
		return nil, fmt.Errorf("list pending outbox: %w", err)
	}
	return out, nil
}

func (r *OutboxRepository) MarkProcessed(ctx context.Context, id uuid.UUID, at time.Time) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	tag, err := q.Exec(ctx, `
		UPDATE outbox_events SET processed_at = $2
		WHERE id = $1 AND processed_at IS NULL`, id, at.UTC().Truncate(time.Microsecond))
	if err != nil {
		return fmt.Errorf("mark outbox processed: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("outbox event %s not pending", id)
	}
	return nil
}

func scanOutbox(row pgx.Row) (*domain.OutboxEvent, error) {
	var e domain.OutboxEvent
	var processed *time.Time
	if err := row.Scan(&e.ID, &e.TenantID, &e.EventType, &e.Payload, &e.CreatedAt, &processed); err != nil {
		return nil, err
	}
	e.CreatedAt = e.CreatedAt.UTC()
	if processed != nil {
		e.ProcessedAt = processed.UTC()
	}
	return &e, nil
}
