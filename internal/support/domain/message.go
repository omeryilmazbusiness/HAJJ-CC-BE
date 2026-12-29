// Package domain holds what a support message is: what a user of the product
// writes to the people who run it.
package domain

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
)

const (
	MinTextLength   = 5
	MaxTextLength   = 4000
	MaxScreenLength = 80
)

var (
	ErrInvalid     = apperr.Invalid("support_message_invalid", "The support message is not valid.")
	ErrUnavailable = apperr.Unavailable("support_unavailable", "The message could not be delivered. Try again later.")
)

// Topic is what a message is about.
type Topic string

const (
	TopicProblem  Topic = "problem"
	TopicQuestion Topic = "question"
	TopicIdea     Topic = "idea"
	TopicAccount  Topic = "account"
)

func (t Topic) valid() bool {
	switch t {
	case TopicProblem, TopicQuestion, TopicIdea, TopicAccount:
		return true
	}
	return false
}

// Message is a valid support message.
type Message struct {
	// ID is chosen by the client and stays the same when it tries again, so
	// that a message whose answer was lost is not delivered twice.
	ID     uuid.UUID
	Topic  Topic
	Text   string
	Screen string
}

// New checks what the user wrote and reports every problem at once.
func New(id uuid.UUID, topic, text, screen string) (Message, error) {
	m := Message{ID: id, Topic: Topic(topic), Text: strings.TrimSpace(text), Screen: OneLine(screen)}
	problems := map[string]string{}
	if id == uuid.Nil {
		problems["id"] = "is required"
	}
	if !m.Topic.valid() {
		problems["topic"] = "must be problem, question, idea or account"
	}
	if n := utf8.RuneCountInString(m.Text); n < MinTextLength || n > MaxTextLength {
		problems["message"] = "must have between 5 and 4000 characters"
	}
	if utf8.RuneCountInString(m.Screen) > MaxScreenLength {
		problems["screen"] = "must have at most 80 characters"
	}
	if len(problems) > 0 {
		return Message{}, ErrInvalid.WithFields(problems)
	}
	return m, nil
}

// OneLine replaces line breaks and other control characters by single spaces.
func OneLine(s string) string {
	return strings.Join(strings.FieldsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
}
