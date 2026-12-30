// Package resetlog "delivers" password reset tokens by writing them to the
// log. It exists so that the reset flow can be exercised on a developer's
// machine before a real channel (SMS, e-mail) is wired in; configuration
// refuses to enable it outside development, because a token in a log is a
// token anyone with log access can redeem.
package resetlog

import (
	"context"
	"log/slog"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/app"
)

// Sender implements the identity module's PasswordResetSender port.
type Sender struct {
	log *slog.Logger
}

func New(log *slog.Logger) *Sender { return &Sender{log: log} }

func (s *Sender) SendPasswordReset(ctx context.Context, notice app.ResetNotice) error {
	s.log.WarnContext(ctx, "password reset token (development delivery: never enable in production)",
		slog.String("tenant", notice.TenantSlug),
		slog.String("email", notice.Email),
		slog.String("phone", notice.Phone),
		slog.String("token", notice.Token),
		slog.Time("expires_at", notice.ExpiresAt))
	return nil
}

func (s *Sender) SendPasswordChanged(ctx context.Context, notice app.ResetNotice) error {
	s.log.InfoContext(ctx, "password was reset", slog.String("tenant", notice.TenantSlug), slog.String("user_id", notice.UserID.String()))
	return nil
}
