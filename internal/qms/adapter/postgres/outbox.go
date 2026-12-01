package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
)

// Outbox writes into the shared outbox_events table.
type Outbox struct{ db *pg.DB }

func NewOutbox(db *pg.DB) *Outbox { return &Outbox{db: db} }

func (o *Outbox) Insert(ctx context.Context, tenantID uuid.UUID, eventType string, payload map[string]any, at time.Time) error {
	q, err := o.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	id, err := uuid.NewV7()
	if err != nil {
		return err
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, `INSERT INTO outbox_events (id, tenant_id, event_type, payload, created_at, processed_at)
		VALUES ($1,$2,$3,$4,$5,NULL)`, id, tenantID, eventType, raw, at.UTC())
	if err != nil {
		return fmt.Errorf("insert qms outbox: %w", err)
	}
	return nil
}
