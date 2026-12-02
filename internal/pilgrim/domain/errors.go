// Package domain holds the pure business model of M11 Pilgrim Experience.
package domain

import "github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"

var (
	ErrSessionInvalid  = apperr.Unauthenticated("pilgrim_session_invalid", "Pilgrim session token is missing, unknown, or expired.")
	ErrQRNotPilgrim    = apperr.Invalid("pilgrim_qr_invalid", "QR label is not a pilgrim tent or sofa label.")
	ErrGuideInvalid    = apperr.Invalid("pilgrim_guide_invalid", "Pilgrim guide data is invalid.")
	ErrGuideNotFound   = apperr.NotFound("pilgrim_guide_not_found", "Pilgrim guide was not found.")
	ErrRequestInvalid  = apperr.Invalid("pilgrim_request_invalid", "Pilgrim request data is invalid.")
	ErrRequestNotFound = apperr.NotFound("pilgrim_request_not_found", "Pilgrim request was not found.")
	ErrRequestState    = apperr.Conflict("pilgrim_request_state_conflict", "Pilgrim request cannot transition from its current state.")
	ErrForbidden       = apperr.Forbidden("pilgrim_forbidden", "Not permitted to perform this pilgrim administration action.")
)
