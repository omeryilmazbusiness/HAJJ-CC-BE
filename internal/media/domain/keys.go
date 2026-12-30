// Package domain holds media key layout and upload rules.
//
// One private Railway bucket holds every tenant's objects. Isolation is by
// key prefix (tenants/{tenant_id}/…), never by a public URL. Clients never
// invent keys: the API issues them with a presigned PUT.
package domain

import (
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Purposes name why an object is stored. They map 1:1 onto key prefixes.
const (
	PurposeWorkEvidence = "work_evidence"
	PurposePhoto        = "photo"
	PurposeVideo        = "video"
	PurposeDocument     = "document"
	PurposeQRLabel      = "qr_label"
	PurposeExport       = "export"
)

// Kinds classify the bytes for evidence / gallery UIs.
const (
	KindPhoto    = "photo"
	KindVideo    = "video"
	KindDocument = "document"
)

// Layout markers live under this synthetic tenant so the bucket browser
// shows the intended tree even before any real tenant uploads.
const LayoutTenant = "_layout"

// ExtensionFor maps a content type to a short, stable file extension.
func ExtensionFor(contentType string) string {
	switch strings.ToLower(strings.TrimSpace(contentType)) {
	case "image/jpeg", "image/jpg":
		return ".jpg"
	case "image/png":
		return ".png"
	case "image/webp":
		return ".webp"
	case "image/heic", "image/heif":
		return ".heic"
	case "application/pdf":
		return ".pdf"
	case "video/mp4":
		return ".mp4"
	case "video/webm":
		return ".webm"
	case "video/quicktime":
		return ".mov"
	case "text/plain":
		return ".txt"
	default:
		return ".bin"
	}
}

// TenantRoot is the isolation prefix for one company.
func TenantRoot(tenantID uuid.UUID) string {
	return "tenants/" + tenantID.String()
}

// BelongsToTenant reports whether key is under that tenant's root.
func BelongsToTenant(key string, tenantID uuid.UUID) bool {
	key = strings.TrimSpace(key)
	prefix := TenantRoot(tenantID) + "/"
	return strings.HasPrefix(key, prefix) && !strings.Contains(key[len(prefix):], "..")
}

// EvidenceKey stores RTT proof for one task unit.
//
//	tenants/{tenant}/work/evidence/{task}/{unit}/{evidence}{ext}
func EvidenceKey(tenantID, taskID, unitID, evidenceID uuid.UUID, contentType string) string {
	return path.Join(
		TenantRoot(tenantID),
		"work", "evidence",
		taskID.String(), unitID.String(),
		evidenceID.String()+ExtensionFor(contentType),
	)
}

// PhotoKey stores a general operational photo (not tied to a task unit).
//
//	tenants/{tenant}/media/photos/{yyyy}/{mm}/{id}{ext}
func PhotoKey(tenantID, objectID uuid.UUID, contentType string, at time.Time) string {
	return datedMedia(tenantID, "photos", objectID, contentType, at)
}

// TempPhotoKey is the quarantine prefix for anonymous QR uploads.
//
//	tenants/{tenant}/media/temp/{session}/{id}{ext}
//
// Bucket lifecycle should expire media/temp/ (e.g. 1 day).
func TempPhotoKey(tenantID, sessionID, objectID uuid.UUID, contentType string) string {
	return path.Join(
		TenantRoot(tenantID),
		"media", "temp",
		sessionID.String(),
		objectID.String()+ExtensionFor(contentType),
	)
}

// IsTempPhotoKey reports whether key is under the tenant quarantine prefix.
func IsTempPhotoKey(tenantID uuid.UUID, objectKey string) bool {
	objectKey = strings.TrimSpace(objectKey)
	prefix := TenantRoot(tenantID) + "/media/temp/"
	return strings.HasPrefix(objectKey, prefix) && !strings.Contains(objectKey[len(prefix):], "..")
}

// CheckTempPhotoKey ensures objectKey is a quarantine photo for this tenant.
func CheckTempPhotoKey(tenantID uuid.UUID, objectKey string) error {
	if !IsTempPhotoKey(tenantID, objectKey) {
		return ErrObjectInvalid.WithFields(map[string]string{
			"object_key": "must be a temp photo key issued for this QR session",
		})
	}
	return nil
}

// DocumentKey stores a general document (contracts, plans, reports).
//
//	tenants/{tenant}/media/documents/{yyyy}/{mm}/{id}{ext}
func DocumentKey(tenantID, objectID uuid.UUID, contentType string, at time.Time) string {
	return datedMedia(tenantID, "documents", objectID, contentType, at)
}

// QRLabelKey stores a generated QR label PNG.
//
//	tenants/{tenant}/qr/labels/{label_id}.png
func QRLabelKey(tenantID, labelID uuid.UUID) string {
	return path.Join(TenantRoot(tenantID), "qr", "labels", labelID.String()+".png")
}

// ExportKey stores a server-side export artifact.
//
//	tenants/{tenant}/exports/{yyyy}/{mm}/{job_id}/{filename}
func ExportKey(tenantID, jobID uuid.UUID, filename string, at time.Time) string {
	at = at.UTC()
	name := path.Base(strings.TrimSpace(filename))
	if name == "" || name == "." || name == "/" {
		name = "export.bin"
	}
	return path.Join(
		TenantRoot(tenantID),
		"exports",
		fmt.Sprintf("%04d", at.Year()),
		fmt.Sprintf("%02d", int(at.Month())),
		jobID.String(),
		name,
	)
}

// LayoutMarkerKeys are empty objects that make the intended tree visible in
// the Railway file browser.
func LayoutMarkerKeys() []string {
	root := "tenants/" + LayoutTenant
	return []string{
		root + "/work/evidence/.keep",
		root + "/media/photos/.keep",
		root + "/media/documents/.keep",
		root + "/qr/labels/.keep",
		root + "/exports/.keep",
		"_readme.txt",
	}
}

// LayoutReadme is the body of the bucket-root readme marker.
const LayoutReadme = `Hajj CC media bucket (private, S3-compatible).

Key layout (one bucket, tenant isolation by prefix):

  tenants/{tenant_uuid}/
    work/evidence/{task_id}/{unit_id}/{evidence_id}.{ext}   # RTT photos/docs
    media/photos/{yyyy}/{mm}/{object_id}.{ext}              # general photos
    media/documents/{yyyy}/{mm}/{object_id}.{ext}           # PDFs / docs
    users/{user_id}/photo/{object_id}.jpg                   # profile photos
    contractors/{contractor_id}/logo/{object_id}.png        # contractor logos
    qr/labels/{label_id}.png                                # QR labels
    exports/{yyyy}/{mm}/{job_id}/{filename}                 # generated exports

Clients never invent keys. The API issues object_key + presigned PUT URL.
Objects are private; browsers download via short-lived presigned GET URLs.
`

func datedMedia(tenantID uuid.UUID, folder string, objectID uuid.UUID, contentType string, at time.Time) string {
	at = at.UTC()
	return path.Join(
		TenantRoot(tenantID),
		"media", folder,
		fmt.Sprintf("%04d", at.Year()),
		fmt.Sprintf("%02d", int(at.Month())),
		objectID.String()+ExtensionFor(contentType),
	)
}

// UserPhotoKey stores the profile photo of a user. Every photo gets a key of
// its own, so that nobody is shown an earlier one out of a cache.
//
//	tenants/{tenant}/users/{user}/photo/{id}.jpg
func UserPhotoKey(tenantID, userID, objectID uuid.UUID) string {
	return path.Join(TenantRoot(tenantID), "users", userID.String(), "photo", objectID.String()+".jpg")
}

// CheckUserPhotoKey ensures objectKey is a profile photo of this tenant.
func CheckUserPhotoKey(tenantID uuid.UUID, objectKey string) error {
	return checkOwned(tenantID, objectKey, "users", "photo")
}

// ContractorLogoKey stores the logo of a contractor, each under a key of its
// own like a profile photo.
//
//	tenants/{tenant}/contractors/{contractor}/logo/{id}.png
func ContractorLogoKey(tenantID, contractorID, objectID uuid.UUID) string {
	return path.Join(TenantRoot(tenantID), "contractors", contractorID.String(), "logo", objectID.String()+".png")
}

// CheckContractorLogoKey ensures objectKey is a logo of this tenant.
func CheckContractorLogoKey(tenantID uuid.UUID, objectKey string) error {
	return checkOwned(tenantID, objectKey, "contractors", "logo")
}

// checkOwned recognises {root}/{folder}/{owner}/{what}/{file}.
func checkOwned(tenantID uuid.UUID, objectKey, folder, what string) error {
	rest, ok := strings.CutPrefix(objectKey, TenantRoot(tenantID)+"/"+folder+"/")
	if parts := strings.Split(rest, "/"); !ok || len(parts) != 3 || parts[1] != what {
		return ErrObjectInvalid.WithFields(map[string]string{"object_key": "must be a " + what + " of this company"})
	}
	return nil
}

// VideoKey stores a short video, of a QR report or of finished work.
//
//	tenants/{tenant}/media/videos/{yyyy}/{mm}/{id}{ext}
func VideoKey(tenantID, objectID uuid.UUID, ext string, at time.Time) string {
	return strings.TrimSuffix(datedMedia(tenantID, "videos", objectID, "", at), ".bin") + ext
}

// CheckVideoKey ensures objectKey sits under the tenant video prefix.
func CheckVideoKey(tenantID uuid.UUID, objectKey string) error {
	if !strings.HasPrefix(objectKey, TenantRoot(tenantID)+"/media/videos/") {
		return ErrObjectInvalid
	}
	return nil
}

// CheckPhotoKey ensures objectKey sits under the tenant photo prefix.
func CheckPhotoKey(tenantID uuid.UUID, objectKey string) error {
	objectKey = strings.TrimSpace(objectKey)
	if !BelongsToTenant(objectKey, tenantID) {
		return ErrObjectInvalid
	}
	prefix := TenantRoot(tenantID) + "/media/photos/"
	if !strings.HasPrefix(objectKey, prefix) {
		return ErrObjectInvalid.WithFields(map[string]string{
			"object_key": "must be a photo key issued for this tenant",
		})
	}
	return nil
}

// CheckEvidenceKey ensures objectKey was issued for this task unit under the tenant.
func CheckEvidenceKey(tenantID, taskID, unitID uuid.UUID, objectKey string) error {
	if !BelongsToTenant(objectKey, tenantID) {
		return ErrObjectInvalid
	}
	gotTask, gotUnit, _, ok := ParseEvidenceKey(objectKey, tenantID)
	if !ok || gotTask != taskID || gotUnit != unitID {
		return ErrObjectInvalid.WithFields(map[string]string{
			"object_key": "must be a work_evidence key issued for this task unit",
		})
	}
	return nil
}

// ParseEvidenceKey extracts task/unit/evidence ids when key matches EvidenceKey.
func ParseEvidenceKey(key string, tenantID uuid.UUID) (taskID, unitID, evidenceID uuid.UUID, ok bool) {
	prefix := TenantRoot(tenantID) + "/work/evidence/"
	if !strings.HasPrefix(key, prefix) {
		return uuid.Nil, uuid.Nil, uuid.Nil, false
	}
	rest := strings.TrimPrefix(key, prefix)
	parts := strings.Split(rest, "/")
	if len(parts) != 3 {
		return uuid.Nil, uuid.Nil, uuid.Nil, false
	}
	taskID, err1 := uuid.Parse(parts[0])
	unitID, err2 := uuid.Parse(parts[1])
	base := parts[2]
	if i := strings.LastIndex(base, "."); i > 0 {
		base = base[:i]
	}
	evidenceID, err3 := uuid.Parse(base)
	if err1 != nil || err2 != nil || err3 != nil {
		return uuid.Nil, uuid.Nil, uuid.Nil, false
	}
	return taskID, unitID, evidenceID, true
}
