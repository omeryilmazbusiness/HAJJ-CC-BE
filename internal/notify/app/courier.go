package app

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/notify/domain"
)

// ErrGone means that the phone takes no messages from here any more.
var ErrGone = errors.New("notify: the phone is gone")

// ErrRefused means that this one message will never be taken.
var ErrRefused = errors.New("notify: the message was refused")

// Sender hands a message to the maker of the browser.
type Sender interface {
	Send(ctx context.Context, m domain.Message) error
}

type queue interface {
	// Claim takes due messages for a while, so that no other worker sends them.
	Claim(ctx context.Context, now, until time.Time, limit int) ([]domain.Message, error)
	// Done forgets messages that were handed over or never will be.
	Done(ctx context.Context, ids []uuid.UUID) error
	Retry(ctx context.Context, id uuid.UUID, at time.Time) error
	// Forget removes phones, and what was still to be sent to them.
	Forget(ctx context.Context, deviceIDs []uuid.UUID) error
	// Expire drops what has become too old to be news.
	Expire(ctx context.Context, before time.Time) error
}

const (
	batchSize  = 200
	maxBatches = 20
	parallel   = 16
	claimFor   = 2 * time.Minute
)

// Courier delivers what is queued.
type Courier struct {
	tx     Transactor
	queue  queue
	sender Sender
	now    func() time.Time
}

func NewCourier(tx Transactor, q queue, sender Sender, now func() time.Time) *Courier {
	return &Courier{tx: tx, queue: q, sender: sender, now: now}
}

// Sent counts what became of the messages of one round. Last is an error of
// one that will be tried again.
type Sent struct {
	Delivered, Dropped, Later int
	Last                      error
}

// Deliver sends the due messages of a tenant.
func (c *Courier) Deliver(ctx context.Context, tenantID uuid.UUID) (Sent, error) {
	var all Sent
	for range maxBatches {
		now := c.now().UTC()
		var batch []domain.Message
		err := c.tx.WithinTenantTx(ctx, tenantID, func(ctx context.Context) error {
			if err := c.queue.Expire(ctx, now.Add(-domain.KeepFor)); err != nil {
				return err
			}
			var err error
			batch, err = c.queue.Claim(ctx, now, now.Add(claimFor), batchSize)
			return err
		})
		if err != nil || len(batch) == 0 {
			return all, err
		}
		results := c.send(ctx, batch)
		if err := c.tx.WithinTenantTx(ctx, tenantID, func(ctx context.Context) error {
			return c.settle(ctx, batch, results, &all)
		}); err != nil {
			return all, err
		}
		if len(batch) < batchSize {
			break
		}
	}
	return all, nil
}

func (c *Courier) send(ctx context.Context, batch []domain.Message) []error {
	results := make([]error, len(batch))
	slots := make(chan struct{}, parallel)
	var wg sync.WaitGroup
	for i, m := range batch {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			results[i] = c.sender.Send(ctx, m)
		})
	}
	wg.Wait()
	return results
}

func (c *Courier) settle(ctx context.Context, batch []domain.Message, results []error, sum *Sent) error {
	var done, gone []uuid.UUID
	for i, m := range batch {
		switch err := results[i]; {
		case err == nil:
			done = append(done, m.ID)
			sum.Delivered++
		case errors.Is(err, ErrGone):
			gone = append(gone, m.Device.ID)
			sum.Dropped++
		case errors.Is(err, ErrRefused), m.Attempts+1 >= domain.MaxAttempts:
			done = append(done, m.ID)
			sum.Dropped++
			sum.Last = err
		default:
			if err := c.queue.Retry(ctx, m.ID, c.now().UTC().Add(domain.RetryAfter(m.Attempts))); err != nil {
				return err
			}
			sum.Later++
			sum.Last = err
		}
	}
	if err := c.queue.Done(ctx, done); err != nil {
		return err
	}
	return c.queue.Forget(ctx, gone)
}
