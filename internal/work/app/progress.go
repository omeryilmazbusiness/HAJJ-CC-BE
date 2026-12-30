package app

import (
	"context"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/work/domain"
)

// Progress says how far the three programmes are in what the caller may see,
// camp by camp or tent by tent.
func (s *Tasks) Progress(ctx context.Context, byTent bool) (*domain.Progress, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	visible := actor.ScopeFor(authz.TaskReadSubtree)
	if visible.Empty() {
		return &domain.Progress{}, nil
	}
	var out *domain.Progress
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		out, err = s.tasks.Progress(ctx, visible, s.now(), byTent)
		return err
	})
	return out, err
}
