// Package postgres appends audit entries to the audit_log table.
package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/audit"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/reqinfo"
)

// Recorder implements audit.Recorder. It writes through the tenant-scoped
// transaction of the context, which gives the log two properties for free:
// an entry belongs to the tenant of the change, and it exists exactly when
// the change it describes was committed.
type Recorder struct {
	db *pg.DB
}

func NewRecorder(db *pg.DB) *Recorder { return &Recorder{db: db} }

func (r *Recorder) Record(ctx context.Context, e audit.Entry) error {
	if e.Action == "" || e.EntityType == "" || e.At.IsZero() {
		return errors.New("audit: an entry needs an action, an entity type and a time")
	}
	// "Some user" is not an answer to "who": an entry that cannot name its
	// user is refused rather than stored under the zero id.
	if e.Actor.Type == audit.ActorUser && e.Actor.ID == uuid.Nil {
		return errors.New("audit: a user actor needs an id")
	}
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	id, err := uuid.NewV7()
	if err != nil {
		return fmt.Errorf("generate audit id: %w", err)
	}
	before, err := jsonOrNull(e.Before)
	if err != nil {
		return err
	}
	after, err := jsonOrNull(e.After)
	if err != nil {
		return err
	}
	var details any
	if len(e.Details) > 0 {
		details = e.Details
	}
	detailsJSON, err := jsonOrNull(details)
	if err != nil {
		return err
	}

	var actorID, entityID *uuid.UUID
	if e.Actor.Type == audit.ActorUser {
		actorID = &e.Actor.ID
	}
	if e.EntityID != uuid.Nil {
		entityID = &e.EntityID
	}
	request := reqinfo.From(ctx)
	// The tenant comes from the transaction, not from the entry: a caller
	// cannot write into another tenant's log even by mistake.
	_, err = q.Exec(ctx, `
		INSERT INTO audit_log (id, tenant_id, occurred_at, actor_type, actor_id, action, entity_type, entity_id,
		                       before, after, details, request_id, ip, user_agent)
		VALUES ($1, app_current_tenant_id(), $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)`,
		id, e.At, string(e.Actor.Type), actorID, e.Action, e.EntityType, entityID,
		before, after, detailsJSON, request.RequestID, request.ClientIP, request.UserAgent)
	if err != nil {
		return fmt.Errorf("record audit entry %s: %w", e.Action, err)
	}
	return nil
}

// jsonOrNull marshals v for a jsonb column, keeping "nothing" as SQL NULL
// rather than the JSON value null.
func jsonOrNull(v any) (*string, error) {
	if v == nil {
		return nil, nil
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("marshal audit value: %w", err)
	}
	s := string(raw)
	return &s, nil
}
