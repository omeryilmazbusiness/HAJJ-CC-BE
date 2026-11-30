// Package tenantctx carries the tenant a request is being served for.
//
// It lives in the shared kernel so that every module can read the current
// tenant without depending on the tenancy module.
package tenantctx

import (
	"context"

	"github.com/google/uuid"
)

// Tenant is the request-scoped view of the resolved tenant.
type Tenant struct {
	ID       uuid.UUID
	Slug     string
	Name     string
	Locale   string
	Timezone string
}

type key struct{}

func With(ctx context.Context, t Tenant) context.Context {
	return context.WithValue(ctx, key{}, t)
}

// From returns the tenant of the current request. ok is false when the request
// did not pass through tenant resolution.
func From(ctx context.Context) (t Tenant, ok bool) {
	t, ok = ctx.Value(key{}).(Tenant)
	return t, ok
}
