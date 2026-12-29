package main

import (
	"context"

	identityapp "github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/config"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/resend"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/tenantctx"
	supportapp "github.com/omeryilmazbusiness/hajj-cc-be/internal/support/app"
)

// supportSenders tells the support module who writes, from identity's profile.
type supportSenders struct {
	profile *identityapp.GetProfile
}

func (s supportSenders) Current(ctx context.Context) (supportapp.Sender, error) {
	p, err := s.profile.Execute(ctx)
	if err != nil {
		return supportapp.Sender{}, err
	}
	sender := supportapp.Sender{UserID: p.User.ID, Name: p.User.FullName, Email: p.User.Email, Phone: p.User.Phone}
	for _, role := range p.Roles {
		sender.Roles = append(sender.Roles, role.RoleName)
	}
	if tenant, ok := tenantctx.From(ctx); ok {
		sender.Company = tenant.Name
	}
	return sender, nil
}

// supportMailer delivers support messages to the configured inbox.
type supportMailer struct {
	client   resend.Client
	from, to string
}

func newSupportMailer(cfg config.Support) supportapp.Mailer {
	if !cfg.Enabled() {
		return nil
	}
	return supportMailer{client: resend.Client{APIKey: cfg.ResendAPIKey, Endpoint: cfg.ResendURL}, from: cfg.From, to: cfg.To}
}

func (m supportMailer) Send(ctx context.Context, mail supportapp.Mail) error {
	return m.client.Send(ctx, mail.Key, resend.Email{From: m.from, To: m.to, ReplyTo: mail.ReplyTo, Subject: mail.Subject, Text: mail.Text})
}
