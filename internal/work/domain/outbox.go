package domain

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// Outbox event types the work module emits.
const (
	EventTaskCreated      = "task.created"
	EventTaskAssigned     = "task.assigned"
	EventTaskCompleted    = "task.completed"
	EventTaskCancelled    = "task.cancelled"
	EventTaskReadyToTest  = "task.ready_to_test"
	EventTaskVerified     = "task.verified"
	EventTaskReturned     = "task.returned"
	EventTaskAcknowledged = "task.acknowledged"
	EventBatchImported    = "work_batch.imported"
	EventTaskWarned       = "task.sla_warned"
	EventTaskBreached     = "task.sla_breached"
	EventTaskEscalated    = "task.sla_escalated"
)

// OutboxEvent is a durable message to be delivered after commit.
type OutboxEvent struct {
	ID          uuid.UUID
	TenantID    uuid.UUID
	EventType   string
	Payload     json.RawMessage
	CreatedAt   time.Time
	ProcessedAt time.Time
}

// NewOutboxEvent builds an unprocessed outbox row.
func NewOutboxEvent(id, tenantID uuid.UUID, eventType string, payload any, now time.Time) (*OutboxEvent, error) {
	if id == uuid.Nil || tenantID == uuid.Nil || eventType == "" {
		return nil, ErrTaskInvalid.WithFields(map[string]string{"outbox": "is incomplete"})
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return &OutboxEvent{
		ID: id, TenantID: tenantID, EventType: eventType,
		Payload: raw, CreatedAt: storable(now),
	}, nil
}

// MarkProcessed stamps delivery time.
func (e *OutboxEvent) MarkProcessed(now time.Time) {
	e.ProcessedAt = storable(now)
}
