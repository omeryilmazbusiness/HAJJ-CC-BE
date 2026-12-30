// Package domain holds pure contractor profile, contract, document, portfolio
// and KPI rules.
package domain

import "github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"

var (
	ErrContractorNotFound = apperr.NotFound("contractor_not_found", "Contractor was not found.")
	ErrCampNotFound       = apperr.NotFound("camp_not_found", "Camp not found.")
	ErrProfileInvalid     = apperr.Invalid("contractor_profile_invalid", "Contractor profile is invalid.")
	ErrContractInvalid    = apperr.Invalid("contractor_contract_invalid", "Contractor contract is invalid.")
	ErrContractNotFound   = apperr.NotFound("contractor_contract_not_found", "Contractor contract was not found.")
	ErrContractDuplicate  = apperr.Conflict("contractor_contract_duplicate", "A contract with this number already exists for the contractor.")
	ErrDocumentInvalid    = apperr.Invalid("contractor_document_invalid", "Contractor document is invalid.")
	ErrDocumentNotFound   = apperr.NotFound("contractor_document_not_found", "Contractor document was not found.")
	ErrMemberInvalid      = apperr.Invalid("contractor_member_invalid", "Contractor member is invalid.")
	ErrMemberNotFound     = apperr.NotFound("contractor_member_not_found", "Contractor member was not found.")
	ErrPortalForbidden    = apperr.Forbidden("contractor_portal_forbidden", "You do not have portal access to this contractor.")
)
