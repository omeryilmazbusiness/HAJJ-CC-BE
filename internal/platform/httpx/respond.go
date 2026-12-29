// Package httpx holds the HTTP plumbing shared by every module: RFC 9457
// problem responses, JSON decoding and the middleware chain.
package httpx

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
)

// Problem is an RFC 9457 (formerly 7807) problem document.
type Problem struct {
	Type      string            `json:"type"`
	Title     string            `json:"title"`
	Status    int               `json:"status"`
	Detail    string            `json:"detail,omitempty"`
	Code      string            `json:"code"`
	RequestID string            `json:"request_id,omitempty"`
	Errors    map[string]string `json:"errors,omitempty"`
}

// statusClientClosedRequest is the de facto status for "client went away".
// Nobody receives it; it only makes the access log truthful.
const statusClientClosedRequest = 499

// HandlerFunc is an http.HandlerFunc that reports failure by returning an
// error instead of writing the response itself.
type HandlerFunc func(w http.ResponseWriter, r *http.Request) error

// Responder turns errors into problem responses. It is the only place that
// decides what an API client gets to see about a failure.
type Responder struct {
	log *slog.Logger
}

func NewResponder(log *slog.Logger) *Responder { return &Responder{log: log} }

// Handle adapts fn to http.Handler.
func (rs *Responder) Handle(fn HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := fn(w, r); err != nil {
			rs.Error(w, r, err)
		}
	})
}

// Error writes err as a problem response. Unclassified errors are logged in
// full and reported to the client as an opaque 500.
func (rs *Responder) Error(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, context.Canceled) && r.Context().Err() != nil {
		w.WriteHeader(statusClientClosedRequest)
		return
	}
	p := problemFor(err)
	p.RequestID = RequestIDFrom(r.Context())
	if p.Status >= http.StatusInternalServerError {
		rs.log.ErrorContext(r.Context(), "request failed",
			slog.String("request_id", p.RequestID),
			slog.String("error", err.Error()))
	}
	writeProblem(w, p)
}

func problemFor(err error) Problem {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return newProblem(http.StatusRequestEntityTooLarge, "body_too_large", "Request body is too large.", nil)
	}
	if e, ok := apperr.As(err); ok {
		if status := statusFor(e.Kind); status != http.StatusInternalServerError {
			return newProblem(status, e.Code, e.Message, e.Fields)
		}
	}
	return internalProblem()
}

func statusFor(kind apperr.Kind) int {
	switch kind {
	case apperr.KindInvalid:
		return http.StatusBadRequest
	case apperr.KindUnauthenticated:
		return http.StatusUnauthorized
	case apperr.KindForbidden:
		return http.StatusForbidden
	case apperr.KindNotFound:
		return http.StatusNotFound
	case apperr.KindConflict:
		return http.StatusConflict
	case apperr.KindRateLimited:
		return http.StatusTooManyRequests
	case apperr.KindUnavailable:
		return http.StatusServiceUnavailable
	default:
		return http.StatusInternalServerError
	}
}

func newProblem(status int, code, detail string, fields map[string]string) Problem {
	return Problem{
		Type:   "about:blank",
		Title:  http.StatusText(status),
		Status: status,
		Detail: detail,
		Code:   code,
		Errors: fields,
	}
}

func internalProblem() Problem {
	return newProblem(http.StatusInternalServerError, "internal_error", "An unexpected error occurred.", nil)
}

func writeProblem(w http.ResponseWriter, p Problem) {
	body, err := json.Marshal(p)
	if err != nil { // a Problem holds only strings and an int
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(p.Status)
	_, _ = w.Write(body)
}

// JSONCompact answers 200 with a long list, compressed when the client can read
// that. Only for answers that repeat nothing the client has sent.
func JSONCompact(w http.ResponseWriter, r *http.Request, v any) error {
	w.Header().Add("Vary", "Accept-Encoding")
	if !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		return JSON(w, http.StatusOK, v)
	}
	var buf bytes.Buffer
	zip := gzip.NewWriter(&buf)
	if err := json.NewEncoder(zip).Encode(v); err != nil {
		return err
	}
	if err := zip.Close(); err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Encoding", "gzip")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf.Bytes())
	return nil
}

// JSON writes v with the given status. The body is encoded before any header
// is sent, so an encoding failure still becomes a clean 500.
func JSON(w http.ResponseWriter, status int, v any) error {
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(v); err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
	return nil
}
