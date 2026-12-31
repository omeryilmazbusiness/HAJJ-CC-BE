package app

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	_ "image/png" // PNG quarantine uploads
	"io"
	"path"
	"time"

	"github.com/google/uuid"
	_ "golang.org/x/image/webp" // WebP quarantine uploads (decode only)

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/media/domain"
)

const (
	// maxQuarantineRead is the hard cap on bytes read from one object.
	maxQuarantineRead = 12 << 20
	// maxVideo is the size up to which a short video is kept.
	maxVideo = 60 << 20
	// maxDecodePixels rejects decompression bombs: a tiny file can declare a
	// huge canvas. 40 megapixels comfortably covers 12 MP phone photos.
	maxDecodePixels = 40_000_000
)

// PresignTempPhoto issues a short-lived quarantine PUT for anonymous QR upload.
// The link takes a file of exactly this size.
func (s *Uploads) PresignTempPhoto(
	ctx context.Context, tenantID, sessionID uuid.UUID, contentType string, size int64, ttl time.Duration,
) (*PresignUploadResult, error) {
	if tenantID == uuid.Nil || sessionID == uuid.Nil {
		return nil, domain.ErrUploadInvalid
	}
	if s.store == nil {
		return nil, domain.ErrStoreDisabled
	}
	ct := domain.NormalizeContentType(contentType)
	switch ct {
	case "image/jpeg", "image/png", "image/webp", "video/mp4", "video/webm", "video/quicktime":
	default:
		// HEIC/HEIF is not accepted: the client converts to JPEG before upload.
		return nil, domain.ErrContentType.WithFields(map[string]string{
			"content_type": "must be image/jpeg, image/png, image/webp (convert HEIC to JPEG on the device), video/mp4, video/webm or video/quicktime",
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
	put, err := s.store.PresignPutURL(ctx, key, ct, size, ttl)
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

// Promote turns one quarantine object into a permanent JPEG photo. It checks
// the magic bytes, decodes (which proves it is a real image), re-encodes to
// drop EXIF and every other metadata block, and writes a new permanent key.
//
// The temporary object is deliberately left in place. The caller deletes it
// with Discard only after the whole issue has committed, so a failed or
// retried verification can run again against the same quarantine objects.
//
// Errors wrapping domain.ErrObjectInvalid or domain.ErrObjectMissing mean the
// upload can never succeed. Any other error is transient and worth retrying.
func (s *Uploads) Promote(ctx context.Context, tenantID uuid.UUID, tempKey string, at time.Time) (permanentKey string, err error) {
	if s.store == nil {
		return "", domain.ErrStoreDisabled
	}
	if err := domain.CheckTempPhotoKey(tenantID, tempKey); err != nil {
		return "", err
	}
	exists, _, size, err := s.store.Head(ctx, tempKey)
	if err != nil {
		return "", err
	}
	if !exists {
		return "", domain.ErrObjectMissing
	}
	if ext := path.Ext(tempKey); isVideoExt(ext) {
		return s.promoteVideo(ctx, tenantID, tempKey, ext, size, at)
	}
	if size > maxQuarantineRead {
		return "", domain.ErrObjectInvalid.WithFields(map[string]string{"object_key": "exceeds maximum size"})
	}
	raw, err := s.readAll(ctx, tempKey)
	if err != nil {
		return "", err
	}
	img, err := decodeImage(raw)
	if err != nil {
		return "", err
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: 85}); err != nil {
		return "", domain.ErrObjectInvalid.WithFields(map[string]string{"object_key": "encode failed"})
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
	return permanentKey, nil
}

// promoteVideo keeps a short video as it is. Only its first bytes are checked:
// unlike a photo it cannot be written anew here, so it is only ever served as a
// download from the private bucket, never by the API.
func (s *Uploads) promoteVideo(ctx context.Context, tenantID uuid.UUID, tempKey, ext string, size int64, at time.Time) (string, error) {
	if size > maxVideo {
		return "", domain.ErrObjectInvalid.WithFields(map[string]string{"object_key": "exceeds maximum size"})
	}
	body, _, _, err := s.store.Get(ctx, tempKey)
	if err != nil {
		return "", err
	}
	defer body.Close()
	head := make([]byte, 12)
	if n, err := io.ReadFull(body, head); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			head = head[:n]
		} else {
			return "", err
		}
	}
	if !looksLikeVideo(head) {
		return "", domain.ErrObjectInvalid.WithFields(map[string]string{"object_key": "not a video"})
	}
	id, err := s.newID()
	if err != nil {
		return "", err
	}
	if at.IsZero() {
		at = s.now().UTC()
	}
	key := domain.VideoKey(tenantID, id, ext, at)
	if err := s.store.Copy(ctx, tempKey, key); err != nil {
		return "", err
	}
	return key, nil
}

func isVideoExt(ext string) bool { return ext == ".mp4" || ext == ".webm" || ext == ".mov" }

// looksLikeVideo checks the leading magic bytes of MP4/QuickTime and WebM.
func looksLikeVideo(b []byte) bool {
	return len(b) >= 12 && (string(b[4:8]) == "ftyp" || string(b[:4]) == "\x1a\x45\xdf\xa3")
}

// Discard deletes a quarantine or permanent photo object. It is best effort
// cleanup; the caller logs failures and a bucket lifecycle rule backs it up.
func (s *Uploads) Discard(ctx context.Context, tenantID uuid.UUID, objectKey string) error {
	if s.store == nil {
		return domain.ErrStoreDisabled
	}
	if domain.CheckTempPhotoKey(tenantID, objectKey) != nil && domain.CheckPhotoKey(tenantID, objectKey) != nil && domain.CheckVideoKey(tenantID, objectKey) != nil {
		return domain.ErrObjectInvalid
	}
	return s.store.Delete(ctx, objectKey)
}

func (s *Uploads) readAll(ctx context.Context, key string) ([]byte, error) {
	body, _, size, err := s.store.Get(ctx, key)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	if size > maxQuarantineRead {
		return nil, domain.ErrObjectInvalid.WithFields(map[string]string{"object_key": "exceeds maximum size"})
	}
	raw, err := io.ReadAll(io.LimitReader(body, maxQuarantineRead+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > maxQuarantineRead {
		return nil, domain.ErrObjectInvalid.WithFields(map[string]string{"object_key": "exceeds maximum size"})
	}
	return raw, nil
}

// decodeImage validates magic bytes, the declared dimensions and the pixel
// data. Every failure is a permanent rejection, never a transient error.
func decodeImage(raw []byte) (image.Image, error) {
	if !looksLikeImage(raw) {
		return nil, domain.ErrObjectInvalid.WithFields(map[string]string{"object_key": "not an image"})
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, domain.ErrObjectInvalid.WithFields(map[string]string{"object_key": "decode failed"})
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > maxDecodePixels {
		return nil, domain.ErrObjectInvalid.WithFields(map[string]string{"object_key": "dimensions out of range"})
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, domain.ErrObjectInvalid.WithFields(map[string]string{"object_key": "decode failed"})
	}
	return img, nil
}

// looksLikeImage checks the leading magic bytes of JPEG, PNG and WebP.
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
