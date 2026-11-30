package httpx

import (
	"net/http"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
)

// ErrInvalidToken is the single answer to every bearer-token problem. It does
// not say what was wrong: a missing, malformed, expired and revoked token all
// look the same to the caller.
var ErrInvalidToken = apperr.Unauthenticated("invalid_token", "Missing or invalid bearer token.")

var errPermissionDenied = apperr.Forbidden("permission_denied", "You are not allowed to do this.")

// RequirePermission admits a request only if its principal holds at least one
// of the given permissions. It must run inside the middleware that
// authenticates the request.
//
// This is the first of two checks: it decides whether the user may perform
// the kind of action at all. Whether they may perform it on a particular
// record is the scope check of the use case.
func RequirePermission(rs *Responder, anyOf ...authz.Permission) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			principal, ok := authz.From(r.Context())
			if !ok {
				w.Header().Set("WWW-Authenticate", "Bearer")
				rs.Error(w, r, ErrInvalidToken)
				return
			}
			for _, perm := range anyOf {
				if principal.Can(perm) {
					next.ServeHTTP(w, r)
					return
				}
			}
			rs.Error(w, r, errPermissionDenied)
		})
	}
}
