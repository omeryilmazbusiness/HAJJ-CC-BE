package main

import (
	"context"
	"time"

	identityapp "github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/config"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/gmail"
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
	client *gmail.Client
	to     string
}

func newSupportMailer(cfg config.Support, client *gmail.Client) supportapp.Mailer {
	if !cfg.Enabled() {
		return nil
	}
	return supportMailer{to: cfg.To, client: client}
}

// newGmail returns the client of the one account that sends every mail.
func newGmail(cfg config.Support) *gmail.Client {
	return gmail.New(gmail.Credentials{
		ClientID: cfg.GmailClientID, ClientSecret: cfg.GmailClientSecret, RefreshToken: cfg.GmailRefreshToken,
	}, cfg.GmailURL, time.Now)
}

func (m supportMailer) Send(ctx context.Context, mail supportapp.Mail) error {
	return m.client.Send(ctx, mail.Key, gmail.Email{To: m.to, ReplyTo: mail.ReplyTo, Subject: mail.Subject, Text: mail.Text})
}
