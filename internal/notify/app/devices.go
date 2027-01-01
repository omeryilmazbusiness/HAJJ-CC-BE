// Package app tells people on their phones what has happened.
package app

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/notify/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
)

type Transactor interface {
	WithinTenantTx(ctx context.Context, tenantID uuid.UUID, fn func(ctx context.Context) error) error
}

type deviceStore interface {
	// Save keeps the phone, or what has changed about it. Whoever used it
	// before hears nothing on it any more.
	Save(ctx context.Context, d domain.Device) error
	Delete(ctx context.Context, userID, id uuid.UUID) error
}

// Devices keeps the phones that want to hear of news.
type Devices struct {
	tx    Transactor
	store deviceStore
	key   string
	now   func() time.Time
}

// NewDevices takes the public key that messages are signed with; "" means
// that nothing can be sent.
func NewDevices(tx Transactor, store deviceStore, key string, now func() time.Time) *Devices {
	return &Devices{tx: tx, store: store, key: key, now: now}
}

// Key is what a browser asks for before it takes messages from this server.
func (s *Devices) Key() (string, error) {
	if s.key == "" {
		return "", domain.ErrPushOff
	}
	return s.key, nil
}

func (s *Devices) Save(ctx context.Context, d domain.Device) error {
	if s.key == "" {
		return domain.ErrPushOff
	}
	actor, err := caller(ctx)
	if err != nil {
		return err
	}
	d.TenantID, d.UserID, d.SessionID = actor.TenantID, actor.UserID, actor.SessionID
	if d, err = domain.NewDevice(d, s.now()); err != nil {
		return err
	}
	return s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error { return s.store.Save(ctx, d) })
}

// Remove forgets a phone of the caller; one that is not there is fine.
func (s *Devices) Remove(ctx context.Context, id uuid.UUID) error {
	actor, err := caller(ctx)
	if err != nil {
		return err
	}
	return s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		return s.store.Delete(ctx, actor.UserID, id)
	})
}

func caller(ctx context.Context) (authz.Principal, error) {
	actor, ok := authz.From(ctx)
	if !ok {
		return authz.Principal{}, apperr.Unauthenticated("unauthenticated", "Authentication is required.")
	}
	return actor, nil
}
