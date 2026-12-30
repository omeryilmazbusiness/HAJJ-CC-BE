package httpx

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
)

// MaxBodyBytes caps JSON request bodies. Uploads never go through the API:
// media uses presigned object-storage URLs.
const MaxBodyBytes = 1 << 20

var errInvalidJSON = apperr.Invalid("invalid_json", "Request body is not valid JSON.")

// DecodeJSON reads exactly one JSON value from the request body into dst.
// Unknown fields are rejected so that client typos surface instead of being
// silently ignored.
func DecodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	return DecodeLargeJSON(w, r, dst, MaxBodyBytes)
}

// DecodeLargeJSON is DecodeJSON for the few routes that legitimately take
// more than MaxBodyBytes, such as a bulk import. The route names its own
// cap; there is no way to ask for none.
func DecodeLargeJSON(w http.ResponseWriter, r *http.Request, dst any, maxBytes int64) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()

	if err := dec.Decode(dst); err != nil {
		return decodeError(err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errInvalidJSON.WithMessage("Request body must contain a single JSON value.")
	}
	return nil
}

var errBodyUnreadable = apperr.Invalid("body_unreadable", "Request body did not arrive completely.")

// BodyError answers for a body that is no JSON and could not be read to its
// end: 413 when it was too large, 400 when it was cut off.
func BodyError(err error) error { return errBodyUnreadable.Wrap(err) }

func decodeError(err error) error {
	var tooLarge *http.MaxBytesError
	var typeErr *json.UnmarshalTypeError
	switch {
	case errors.As(err, &tooLarge):
		return errInvalidJSON.Wrap(err) // Responder reports the wrapped error as 413
	case errors.Is(err, io.EOF):
		return errInvalidJSON.WithMessage("Request body is empty.")
	case errors.As(err, &typeErr) && typeErr.Field != "":
		return errInvalidJSON.WithFields(map[string]string{typeErr.Field: "has the wrong type"})
	}
	// encoding/json exposes unknown fields only through the message.
	if name, ok := strings.CutPrefix(err.Error(), "json: unknown field "); ok {
		return errInvalidJSON.WithFields(map[string]string{strings.Trim(name, `"`): "is not a known field"})
	}
	return errInvalidJSON
}
