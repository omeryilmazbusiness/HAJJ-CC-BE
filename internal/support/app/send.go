// Package app holds the support module's use case.
package app

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/support/domain"
)

// Sender is the signed-in user who writes, as the server knows them.
type Sender struct {
	UserID  uuid.UUID
	Name    string
	Email   string
	Phone   string
	Roles   []string
	Company string
}

// Senders tells who makes the current request.
type Senders interface {
	Current(ctx context.Context) (Sender, error)
}

// Mail is one plain-text mail to the support inbox.
type Mail struct {
	// Key is the same for every attempt to deliver the same message.
	Key     string
	Subject string
	Text    string
	// ReplyTo is the user's address, or empty when the account has none.
	ReplyTo string
}

// Mailer delivers to the support inbox. Where that is, only its adapter knows.
type Mailer interface {
	Send(ctx context.Context, m Mail) error
}

// SendMessage delivers a user's message to the support inbox.
type SendMessage struct {
	senders Senders
	mailer  Mailer // nil: support mail is not configured
}

func NewSendMessage(senders Senders, mailer Mailer) *SendMessage {
	return &SendMessage{senders: senders, mailer: mailer}
}

type Command struct {
	ID     uuid.UUID
	Topic  string
	Text   string
	Screen string
}

// Execute returns only after the mail provider took the message: a user is
// never told that something was sent when it was not.
func (uc *SendMessage) Execute(ctx context.Context, cmd Command) error {
	message, err := domain.New(cmd.ID, cmd.Topic, cmd.Text, cmd.Screen)
	if err != nil {
		return err
	}
	if uc.mailer == nil {
		return domain.ErrUnavailable
	}
	sender, err := uc.senders.Current(ctx)
	if err != nil {
		return err
	}
	if err := uc.mailer.Send(ctx, compose(message, sender)); err != nil {
		return domain.ErrUnavailable.Wrap(err)
	}
	return nil
}

// The support team reads Turkish, so the mail around the message is Turkish.
var topicNames = map[domain.Topic]string{
	domain.TopicProblem:  "Sorun",
	domain.TopicQuestion: "Soru",
	domain.TopicIdea:     "Öneri",
	domain.TopicAccount:  "Hesap ve giriş",
}

const subjectTextLength = 60

func compose(m domain.Message, s Sender) Mail {
	start := []rune(domain.OneLine(m.Text))
	if len(start) > subjectTextLength {
		start = append(start[:subjectTextLength], '…')
	}

	var b strings.Builder
	b.WriteString(m.Text)
	b.WriteString("\n\n----------------------------------------\n")
	line := func(label, value string) {
		if value = domain.OneLine(value); value != "" {
			fmt.Fprintf(&b, "%s: %s\n", label, value)
		}
	}
	line("Konu", topicNames[m.Topic])
	line("Gönderen", s.Name)
	line("E-posta", s.Email)
	line("Telefon", s.Phone)
	line("Şirket", s.Company)
	line("Rol", strings.Join(s.Roles, ", "))
	line("Ekran", m.Screen)
	line("Mesaj no", m.ID.String())
	if s.Email != "" {
		b.WriteString("\nBu maili yanıtlarsanız yanıt doğrudan kullanıcıya gider.\n")
	} else {
		b.WriteString("\nKullanıcının e-posta adresi yok, bu maile verilen yanıt ona ulaşmaz.\n")
	}
	return Mail{
		// The user is part of the key, so nobody can block another's message.
		Key:     "support/" + s.UserID.String() + "/" + m.ID.String(),
		Subject: "HAJJ 360 Destek | " + topicNames[m.Topic] + ": " + string(start),
		Text:    b.String(),
		ReplyTo: s.Email,
	}
}
