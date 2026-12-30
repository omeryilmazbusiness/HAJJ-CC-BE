// Package domain holds the pure business model of M10 Announcements.
package domain

import "github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"

var (
	ErrAnnouncementNotFound = apperr.NotFound("announcement_not_found", "Announcement was not found.")
	ErrAnnouncementInvalid  = apperr.Invalid("announcement_invalid", "Announcement data is invalid.")
	ErrAnnouncementState    = apperr.Conflict("announcement_state_conflict", "Announcement cannot transition from its current state.")
	ErrAnnouncementExists   = apperr.Conflict("announcement_exists", "An announcement with this id already exists.")
	ErrNotRecipient         = apperr.Forbidden("announcement_not_recipient", "You are not a recipient of this announcement.")
	ErrScopeForbidden       = apperr.Forbidden("announcement_scope_forbidden", "Not permitted to publish announcements in this scope.")
)
