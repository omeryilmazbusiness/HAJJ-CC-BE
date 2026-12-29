// Package apperr is the error vocabulary shared by every module.
//
// Domain and application code return *Error values; transport adapters map
// Kind to a status code. Anything that is not an *Error is treated as an
// internal failure and never shown to API clients.
package apperr

import (
	"errors"
	"maps"
)

// Kind classifies an error independently of any transport.
type Kind uint8

const (
	// KindInternal is the zero value so that unclassified errors fail closed.
	KindInternal Kind = iota
	KindInvalid
	KindUnauthenticated
	KindForbidden
	KindNotFound
	KindConflict
	KindRateLimited
	// KindUnavailable is a dependency that does not work right now: the
	// request was fine and may be repeated.
	KindUnavailable
)

// Error is a classified error that is safe to show to API clients.
type Error struct {
	Kind Kind
	// Code is a stable, machine-readable identifier such as "tenant_slug_taken".
	Code string
	// Message is human readable and must not contain internal details.
	Message string
	// Fields holds per-field validation messages, keyed by API field name.
	Fields map[string]string

	cause error
}

func New(kind Kind, code, message string) *Error {
	return &Error{Kind: kind, Code: code, Message: message}
}

func Invalid(code, message string) *Error         { return New(KindInvalid, code, message) }
func Unauthenticated(code, message string) *Error { return New(KindUnauthenticated, code, message) }
func Forbidden(code, message string) *Error       { return New(KindForbidden, code, message) }
func NotFound(code, message string) *Error        { return New(KindNotFound, code, message) }
func Conflict(code, message string) *Error        { return New(KindConflict, code, message) }
func RateLimited(code, message string) *Error     { return New(KindRateLimited, code, message) }

func Unavailable(code, message string) *Error { return New(KindUnavailable, code, message) }

func (e *Error) Error() string {
	if e.cause != nil {
		return e.Code + ": " + e.Message + ": " + e.cause.Error()
	}
	return e.Code + ": " + e.Message
}

func (e *Error) Unwrap() error { return e.cause }

// Is matches on Code, so errors.Is(err, ErrSlugTaken) holds for copies that
// carry extra fields, a different message or a cause.
func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	return ok && t.Code == e.Code
}

// WithMessage returns a copy with a more specific message.
func (e *Error) WithMessage(message string) *Error {
	c := e.clone()
	c.Message = message
	return c
}

// WithFields returns a copy carrying per-field validation messages.
func (e *Error) WithFields(fields map[string]string) *Error {
	c := e.clone()
	c.Fields = maps.Clone(fields)
	return c
}

// Wrap returns a copy that keeps cause for logs and errors.Is/As.
func (e *Error) Wrap(cause error) *Error {
	c := e.clone()
	c.cause = cause
	return c
}

func (e *Error) clone() *Error {
	c := *e
	c.Fields = maps.Clone(e.Fields)
	return &c
}

// As reports whether err is, or wraps, an *Error.
func As(err error) (*Error, bool) {
	var e *Error
	ok := errors.As(err, &e)
	return e, ok
}

// KindOf returns the Kind of err, or KindInternal if err is unclassified.
func KindOf(err error) Kind {
	if e, ok := As(err); ok {
		return e.Kind
	}
	return KindInternal
}
