package domain

import "github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"

var (
	ErrUploadInvalid = apperr.Invalid("media_upload_invalid", "Upload request is invalid.")
	ErrObjectInvalid = apperr.Invalid("media_object_invalid", "Object key is invalid for this tenant.")
	ErrObjectMissing = apperr.Conflict("media_object_missing", "Object has not been uploaded yet.")
	ErrStoreDisabled = apperr.Conflict("media_store_disabled", "Object storage is not configured.")
	ErrPhotoInvalid  = apperr.Invalid("photo_invalid", "The photo must be a JPG, PNG or WebP picture.")
	ErrLogoInvalid   = apperr.Invalid("logo_invalid", "The logo must be a JPG, PNG or WebP picture.")
	ErrContentType   = apperr.Invalid("media_content_type_invalid", "Content type is not allowed for this purpose.")
)
