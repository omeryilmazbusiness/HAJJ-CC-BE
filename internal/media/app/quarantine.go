package app

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"
	_ "image/png"
	"io"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/media/domain"
)

const maxQuarantineRead = 12 << 20 // 12 MiB hard cap when decoding

// PresignTempPhoto issues a short-lived quarantine PUT for anonymous QR upload.
func (s *Uploads) PresignTempPhoto(
	ctx context.Context, tenantID, sessionID uuid.UUID, contentType string, ttl time.Duration,
) (*PresignUploadResult, error) {
	if tenantID == uuid.Nil || sessionID == uuid.Nil {
		return nil, domain.ErrUploadInvalid
	}
	if s.store == nil {
		return nil, domain.ErrStoreDisabled
	}
	ct := domain.NormalizeContentType(contentType)
	switch ct {
	case "image/jpeg", "image/png", "image/webp":
	default:
		return nil, domain.ErrContentType.WithFields(map[string]string{
			"content_type": "must be image/jpeg, image/png or image/webp",
		})
	}
	if ttl <= 0 {
		ttl = 90 * time.Second
	}
	id, err := s.newID()
	if err != nil {
		return nil, err
	}
	key := domain.TempPhotoKey(tenantID, sessionID, id, ct)
	put, err := s.store.PresignPutURL(ctx, key, ct, ttl)
	if err != nil {
		return nil, err
	}
	return &PresignUploadResult{
		ObjectKey: key, ObjectID: id, Kind: domain.KindPhoto, ContentType: ct,
		UploadURL: put.URL, Headers: put.Headers, ExpiresAt: put.ExpiresAt,
	}, nil
}

// EnsureTempUploaded verifies a quarantine object exists and respects maxBytes.
func (s *Uploads) EnsureTempUploaded(ctx context.Context, tenantID uuid.UUID, objectKey string, maxBytes int64) (size int64, contentType string, err error) {
	if err := domain.CheckTempPhotoKey(tenantID, objectKey); err != nil {
		return 0, "", err
	}
	if s.store == nil {
		return 0, "", nil
	}
	exists, ct, sz, err := s.store.Head(ctx, objectKey)
	if err != nil {
		return 0, "", err
	}
	if !exists {
		return 0, "", domain.ErrObjectMissing
	}
	if maxBytes > 0 && sz > maxBytes {
		return sz, ct, domain.ErrObjectInvalid.WithFields(map[string]string{
			"object_key": "exceeds maximum size",
		})
	}
	return sz, ct, nil
}

// ScrubAndPromote reads a temp object, validates magic bytes, re-encodes to strip
// EXIF/metadata, writes a permanent photo key, and deletes the temp object.
func (s *Uploads) ScrubAndPromote(ctx context.Context, tenantID uuid.UUID, tempKey string, at time.Time) (permanentKey string, err error) {
	if s.store == nil {
		return "", domain.ErrStoreDisabled
	}
	if err := domain.CheckTempPhotoKey(tenantID, tempKey); err != nil {
		return "", err
	}
	body, _, size, err := s.store.Get(ctx, tempKey)
	if err != nil {
		return "", err
	}
	defer body.Close()
	if size > maxQuarantineRead {
		return "", domain.ErrObjectInvalid
	}
	raw, err := io.ReadAll(io.LimitReader(body, maxQuarantineRead+1))
	if err != nil {
		return "", err
	}
	if int64(len(raw)) > maxQuarantineRead {
		return "", domain.ErrObjectInvalid
	}
	if !looksLikeImage(raw) {
		return "", domain.ErrObjectInvalid.WithFields(map[string]string{"object_key": "not an image"})
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return "", domain.ErrObjectInvalid.WithFields(map[string]string{"object_key": "decode failed"})
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: 85}); err != nil {
		return "", err
	}
	id, err := s.newID()
	if err != nil {
		return "", err
	}
	if at.IsZero() {
		at = s.now().UTC()
	}
	permanentKey = domain.PhotoKey(tenantID, id, "image/jpeg", at)
	if err := s.store.Put(ctx, PutRequest{
		Key: permanentKey, ContentType: "image/jpeg", Body: bytes.NewReader(out.Bytes()), Size: int64(out.Len()),
	}); err != nil {
		return "", err
	}
	_ = s.store.Delete(ctx, tempKey)
	return permanentKey, nil
}

func looksLikeImage(b []byte) bool {
	if len(b) < 3 {
		return false
	}
	if b[0] == 0xFF && b[1] == 0xD8 && b[2] == 0xFF {
		return true
	}
	if len(b) >= 8 && string(b[0:8]) == "\x89PNG\r\n\x1a\n" {
		return true
	}
	if len(b) >= 12 && string(b[0:4]) == "RIFF" && string(b[8:12]) == "WEBP" {
		return true
	}
	return false
}
