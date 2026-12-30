package main

import (
	"bytes"
	"context"
	htmltemplate "html/template"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	identityapp "github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/gmail"
)

// passwordMailer brings password reset links to the inbox of their owner.
//
// It answers before the mail has left: waiting for it would tell a stranger,
// by the time the answer takes, whether an address has an account.
type passwordMailer struct {
	client *gmail.Client
	// webApp is the address of the web app, with {tenant} for the company.
	webApp string
	log    *slog.Logger
	pause  time.Duration
}

func webAppURL(base, slug string) string { return strings.ReplaceAll(base, "{tenant}", slug) }

type mailWords struct{ Subject, Hello, Body, Button, Copy, Foot, Dir, Lang string }

func (m passwordMailer) SendPasswordReset(ctx context.Context, n identityapp.ResetNotice) error {
	minutes := time.Until(n.ExpiresAt).Round(time.Minute) / time.Minute
	w := mailWords{Dir: "ltr", Lang: "en",
		Subject: "Choose a new password for HAJJ 360", Hello: "Hello " + n.FullName + ",",
		Body:   "somebody asked for a new password for your HAJJ 360 account at " + n.Company + ". The link works once, for " + digits(int(minutes)) + " minutes.",
		Button: "Choose a new password", Copy: "If the button does not work, open this address:",
		Foot: "If this was not you, ignore this message. Your password stays as it is.",
	}
	if n.Locale == "ar" {
		w = mailWords{Dir: "rtl", Lang: "ar",
			Subject: "اختر كلمة مرور جديدة لحسابك في HAJJ 360", Hello: "مرحبًا " + n.FullName + "،",
			Body:   "طُلبت كلمة مرور جديدة لحسابك في HAJJ 360 لدى " + n.Company + ". يعمل الرابط مرة واحدة خلال " + digits(int(minutes)) + " دقيقة.",
			Button: "اختيار كلمة مرور جديدة", Copy: "إذا لم يعمل الزر، افتح هذا العنوان:",
			Foot: "إذا لم تطلب ذلك، فتجاهل هذه الرسالة. تبقى كلمة مرورك كما هي.",
		}
	}
	// Behind the # the token reaches no server log and no other site.
	m.deliver(ctx, n, w, webAppURL(m.webApp, n.TenantSlug)+"/reset-password#token="+n.Token)
	return nil
}

func (m passwordMailer) SendPasswordChanged(ctx context.Context, n identityapp.ResetNotice) error {
	w := mailWords{Dir: "ltr", Lang: "en",
		Subject: "Your HAJJ 360 password was changed", Hello: "Hello " + n.FullName + ",",
		Body: "the password of your HAJJ 360 account at " + n.Company + " has just been replaced, and every device was signed out.",
		Foot: "If this was not you, tell your manager at once.",
	}
	if n.Locale == "ar" {
		w = mailWords{Dir: "rtl", Lang: "ar",
			Subject: "تم تغيير كلمة مرورك في HAJJ 360", Hello: "مرحبًا " + n.FullName + "،",
			Body: "تم للتو استبدال كلمة مرور حسابك في HAJJ 360 لدى " + n.Company + "، وسُجّل الخروج من جميع الأجهزة.",
			Foot: "إذا لم تكن أنت من فعل ذلك، فأبلغ مديرك فورًا.",
		}
	}
	m.deliver(ctx, n, w, "")
	return nil
}

func digits(n int) string { return strconv.Itoa(n) }

func (m passwordMailer) deliver(ctx context.Context, n identityapp.ResetNotice, w mailWords, link string) {
	who := []any{slog.String("tenant", n.TenantSlug), slog.String("user_id", n.UserID.String())}
	if n.Email == "" {
		m.log.WarnContext(ctx, "no password mail: the user has no e-mail address", who...)
		return
	}
	var html bytes.Buffer
	if err := passwordMail.Execute(&html, struct {
		mailWords
		Link string
	}{w, link}); err != nil {
		m.log.ErrorContext(ctx, "write password mail", slog.String("error", err.Error()))
		return
	}
	parts := []string{w.Hello, w.Body}
	if link != "" {
		parts = append(parts, link)
	}
	mail := gmail.Email{To: n.Email, Subject: w.Subject, Text: strings.Join(append(parts, w.Foot), "\n\n") + "\n", HTML: html.String()}
	key := uuid.NewString()
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		var err error
		for try := range 3 {
			if try > 0 {
				time.Sleep(m.pause * time.Duration(try))
			}
			if err = m.client.Send(ctx, key, mail); err == nil {
				m.log.InfoContext(ctx, "password mail sent", who...)
				return
			}
		}
		m.log.ErrorContext(ctx, "password mail was not delivered", append(who, slog.String("error", err.Error()))...)
	}()
}

var passwordMail = htmltemplate.Must(htmltemplate.New("mail").Parse(`<!doctype html>
<html lang="{{.Lang}}" dir="{{.Dir}}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>{{.Subject}}</title></head>
<body style="margin:0;background:#eef2f7;font-family:Arial,Helvetica,sans-serif;color:#12233a">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="padding:32px 16px"><tr><td align="center">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="max-width:520px;background:#ffffff;border-radius:14px;overflow:hidden">
<tr><td style="background:#0b1a2e;color:#ffffff;padding:22px 32px;font-size:18px;font-weight:bold" dir="ltr" align="{{if eq .Dir "rtl"}}right{{else}}left{{end}}">HAJJ 360</td></tr>
<tr><td dir="{{.Dir}}" style="padding:32px;font-size:16px;line-height:1.6">
<p style="margin:0 0 12px">{{.Hello}}</p><p style="margin:0 0 24px">{{.Body}}</p>
{{if .Link}}<p style="margin:0 0 24px"><a href="{{.Link}}" style="display:inline-block;background:#0b1a2e;color:#ffffff;text-decoration:none;padding:13px 24px;border-radius:9px;font-weight:bold">{{.Button}}</a></p>
<p style="margin:0 0 4px;font-size:13px;color:#5a6b80">{{.Copy}}</p><p dir="ltr" style="margin:0 0 24px;font-size:13px;word-break:break-all"><a href="{{.Link}}" style="color:#1d5fa8">{{.Link}}</a></p>{{end}}
<p style="margin:0;font-size:14px;color:#5a6b80">{{.Foot}}</p>
</td></tr></table></td></tr></table></body></html>
`))
