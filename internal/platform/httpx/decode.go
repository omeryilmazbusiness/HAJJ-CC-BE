package httpx

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
)

// MaxBodyBytes caps JSON request bodies. Uploads do not go through the API:
// media uses presigned object-storage URLs. The exception are profile photos
// and logos, which the API makes anew.
const MaxBodyBytes = 1 << 20

// MaxPictureBytes caps the picture that a photo or a logo is made of. A phone
// takes photos of 2 to 5 MB.
const MaxPictureBytes = 8 << 20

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

// ReadBody returns a body that is no JSON, such as a small picture. It
// answers 413 when it is larger than maxBytes and 400 when it was cut off.
func ReadBody(w http.ResponseWriter, r *http.Request, maxBytes int64) ([]byte, error) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBytes))
	if err != nil {
		return nil, errBodyUnreadable.Wrap(err) // Responder reports a wrapped MaxBytesError as 413
	}
	return body, nil
}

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
