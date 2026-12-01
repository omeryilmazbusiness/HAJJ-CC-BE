package app

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/audit"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/work/domain"
)

// Escalator polls due SLA deadlines for one tenant and emits outbox events.
type Escalator struct {
	base
	tasks  taskStore
	outbox outboxStore
}

func NewEscalator(tx Transactor, tasks taskStore, outbox outboxStore, log audit.Recorder, now func() time.Time) *Escalator {
	return &Escalator{base: base{tx: tx, log: log, now: now}, tasks: tasks, outbox: outbox}
}

// ProcessTenant handles warn and breach for one tenant. It is safe to call
// repeatedly: flags on the task prevent duplicate emissions.
func (e *Escalator) ProcessTenant(ctx context.Context, tenantID uuid.UUID, batch int) (warned, breached int, err error) {
	if batch <= 0 {
		batch = 100
	}
	err = e.tx.WithinTenantTx(ctx, tenantID, func(ctx context.Context) error {
		now := e.now()
		dueWarn, err := e.tasks.DueForWarn(ctx, now, batch)
		if err != nil {
			return err
		}
		for _, task := range dueWarn {
			if err := task.MarkWarned(now); err != nil {
				return err
			}
			if err := e.tasks.Update(ctx, task); err != nil {
				return err
			}
			if err := enqueue(ctx, e.outbox, tenantID, domain.EventTaskWarned, taskPayload(task), now); err != nil {
				return err
			}
			if err := e.recordSystem(ctx, entityTask, didWarn, task.ID, map[string]any{"warn_at": task.WarnAt}); err != nil {
				return err
			}
			warned++
		}
		dueBreach, err := e.tasks.DueForBreach(ctx, now, batch)
		if err != nil {
			return err
		}
		for _, task := range dueBreach {
			if err := task.MarkBreached(now); err != nil {
				return err
			}
			if err := e.tasks.Update(ctx, task); err != nil {
				return err
			}
			if err := enqueue(ctx, e.outbox, tenantID, domain.EventTaskBreached, taskPayload(task), now); err != nil {
				return err
			}
			if err := e.recordSystem(ctx, entityTask, didBreach, task.ID, map[string]any{"breach_at": task.BreachAt}); err != nil {
				return err
			}
			breached++
		}
		return nil
	})
	return warned, breached, err
}
