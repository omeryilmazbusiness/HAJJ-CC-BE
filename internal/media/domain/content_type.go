package domain

import "strings"

// AllowedContentTypes lists MIME types accepted per purpose.
func AllowedContentTypes(purpose string) []string {
	switch purpose {
	case PurposeWorkEvidence, PurposePhoto:
		return []string{
			"image/jpeg", "image/png", "image/webp", "image/heic", "image/heif",
		}
	case PurposeVideo:
		return []string{"video/mp4", "video/webm", "video/quicktime"}
	case PurposeDocument:
		return []string{
			"application/pdf",
			"image/jpeg", "image/png", // scanned docs
			"text/plain",
		}
	case PurposeQRLabel:
		return []string{"image/png"}
	case PurposeExport:
		return []string{
			"application/pdf",
			"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
			"text/csv",
			"application/json",
			"application/zip",
		}
	default:
		return nil
	}
}

// NormalizeContentType lowercases and strips parameters ("image/jpeg; charset=…" → "image/jpeg").
func NormalizeContentType(raw string) string {
	ct := strings.ToLower(strings.TrimSpace(raw))
	if i := strings.IndexByte(ct, ';'); i >= 0 {
		ct = strings.TrimSpace(ct[:i])
	}
	if ct == "image/jpg" {
		return "image/jpeg"
	}
	return ct
}

// ContentTypeAllowed reports whether ct may be uploaded for purpose.
func ContentTypeAllowed(purpose, contentType string) bool {
	ct := NormalizeContentType(contentType)
	for _, allowed := range AllowedContentTypes(purpose) {
		if ct == allowed {
			return true
		}
	}
	return false
}

// KindForPurpose picks the evidence/gallery kind for a purpose.
func KindForPurpose(purpose, requestedKind string) string {
	requestedKind = strings.TrimSpace(requestedKind)
	switch purpose {
	case PurposeWorkEvidence:
		switch requestedKind {
		case KindPhoto, KindDocument:
			return requestedKind
		default:
			return KindPhoto
		}
	case PurposePhoto, PurposeQRLabel:
		return KindPhoto
	case PurposeVideo:
		return KindVideo
	case PurposeDocument, PurposeExport:
		return KindDocument
	default:
		return requestedKind
	}
}
