// Package audit is the port every module records its security-relevant
// actions through. The log is append-only: there is no way to change or
// remove an entry, in this package or in the database.
package audit

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// ActorType says what kind of party performed an action.
type ActorType string

const (
	// ActorUser is a user of the tenant.
	ActorUser ActorType = "user"
	// ActorPlatform is a platform operator acting through the control plane.
	ActorPlatform ActorType = "platform"
	// ActorSystem is the product itself: a worker or a scheduled job.
	ActorSystem ActorType = "system"
)

// Actor is who performed an action. ID is set only for ActorUser.
//
// Some actions are attempts by someone not signed in: a refused sign-in, a
// password reset request. Their actor is the account the attempt was made
// on, which is the only identity there is to record; the action's name says
// that it was an attempt, and the entry carries the request's address.
type Actor struct {
	Type ActorType
	ID   uuid.UUID
}

func User(id uuid.UUID) Actor { return Actor{Type: ActorUser, ID: id} }
func Platform() Actor         { return Actor{Type: ActorPlatform} }
func System() Actor           { return Actor{Type: ActorSystem} }

// Entry is one audited action: who did what to which record, and when.
type Entry struct {
	At    time.Time
	Actor Actor
	// Action is a stable dotted name such as "role.permissions_changed".
	Action string
	// EntityType and EntityID name the record the action was about.
	EntityType string
	EntityID   uuid.UUID
	// Before and After are the record's state around the change, in a form
	// that marshals to JSON. Either may be nil. They must never hold secrets.
	Before any
	After  any
	// Details holds facts that are not record state, such as a refusal reason.
	Details map[string]any
}

// Recorder appends entries to the audit log of the tenant bound to ctx's
// transaction, so an entry commits or rolls back together with the change it
// describes.
type Recorder interface {
	Record(ctx context.Context, e Entry) error
}
