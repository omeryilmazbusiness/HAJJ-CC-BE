package app_test

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/media/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/media/domain"
)

func TestPromoteReencodesPNGAndKeepsQuarantineUntilDiscard(t *testing.T) {
	ctx := context.Background()
	tenant, session := uuid.New(), uuid.New()
	store := newMemObjects()
	uploads := app.NewUploads(store, time.Minute, time.Minute, time.Now)

	tempKey := domain.TempPhotoKey(tenant, session, uuid.New(), "image/png")
	store.objects[tempKey] = encodePNG(t)

	permanent, err := uploads.Promote(ctx, tenant, tempKey, time.Now())
	if err != nil {
		t.Fatalf("promote: %v", err)
	}
	if err := domain.CheckPhotoKey(tenant, permanent); err != nil {
		t.Fatalf("permanent key %q is not a tenant photo key: %v", permanent, err)
	}
	out := store.objects[permanent]
	if _, format, err := image.DecodeConfig(bytes.NewReader(out)); err != nil || format != "jpeg" {
		t.Fatalf("permanent object is %q (err %v), want jpeg", format, err)
	}
	if _, ok := store.objects[tempKey]; !ok {
		t.Fatal("promote must not delete the quarantine object; Discard does that after commit")
	}

	if err := uploads.Discard(ctx, tenant, tempKey); err != nil {
		t.Fatalf("discard: %v", err)
	}
	if _, ok := store.objects[tempKey]; ok {
		t.Fatal("discard should delete the quarantine object")
	}
}

func TestPromoteKeepsAVideoAndRefusesWhatIsNone(t *testing.T) {
	ctx, tenant := context.Background(), uuid.New()
	store := newMemObjects()
	uploads := app.NewUploads(store, time.Minute, time.Minute, time.Now)
	for ct, head := range map[string]string{"video/mp4": "\x00\x00\x00\x18ftypmp42", "video/webm": "\x1a\x45\xdf\xa3\x01\x00\x00\x00\x00\x00\x00\x1f"} {
		key := domain.TempPhotoKey(tenant, uuid.New(), uuid.New(), ct)
		store.objects[key] = []byte(head + "rest")
		permanent, err := uploads.Promote(ctx, tenant, key, time.Now())
		if err != nil || domain.CheckVideoKey(tenant, permanent) != nil || string(store.objects[permanent]) != head+"rest" {
			t.Fatalf("%s: %q %v", ct, permanent, err)
		}
		if err := uploads.Discard(ctx, tenant, permanent); err != nil {
			t.Fatalf("discard: %v", err)
		}
		store.objects[key] = []byte("<script>")
		if _, err := uploads.Promote(ctx, tenant, key, time.Now()); !errors.Is(err, domain.ErrObjectInvalid) {
			t.Fatalf("%s: a file that is no video gave %v", ct, err)
		}
	}
}

func TestPromoteAcceptsWebP(t *testing.T) {
	ctx := context.Background()
	tenant, session := uuid.New(), uuid.New()
	store := newMemObjects()
	uploads := app.NewUploads(store, time.Minute, time.Minute, time.Now)

	raw, err := os.ReadFile("testdata/sample.webp")
	if err != nil {
		t.Fatal(err)
	}
	tempKey := domain.TempPhotoKey(tenant, session, uuid.New(), "image/webp")
	store.objects[tempKey] = raw

	permanent, err := uploads.Promote(ctx, tenant, tempKey, time.Now())
	if err != nil {
		t.Fatalf("webp promote: %v", err)
	}
	if _, format, err := image.DecodeConfig(bytes.NewReader(store.objects[permanent])); err != nil || format != "jpeg" {
		t.Fatalf("webp re-encode: format %q err %v", format, err)
	}
}

func TestPromoteRejectsWhatIsNotAnImage(t *testing.T) {
	ctx := context.Background()
	tenant, session := uuid.New(), uuid.New()
	store := newMemObjects()
	uploads := app.NewUploads(store, time.Minute, time.Minute, time.Now)

	tempKey := domain.TempPhotoKey(tenant, session, uuid.New(), "image/jpeg")
	store.objects[tempKey] = []byte("<html>definitely not a jpeg</html>")

	_, err := uploads.Promote(ctx, tenant, tempKey, time.Now())
	if !errors.Is(err, domain.ErrObjectInvalid) {
		t.Fatalf("fake image must be a permanent rejection, got %v", err)
	}
}

func TestPromoteMissingObjectIsPermanent(t *testing.T) {
	uploads := app.NewUploads(newMemObjects(), time.Minute, time.Minute, time.Now)
	tenant := uuid.New()
	key := domain.TempPhotoKey(tenant, uuid.New(), uuid.New(), "image/jpeg")

	_, err := uploads.Promote(context.Background(), tenant, key, time.Now())
	if !errors.Is(err, domain.ErrObjectMissing) {
		t.Fatalf("missing quarantine object: got %v", err)
	}
}

func TestPromoteStorageFailureIsTransient(t *testing.T) {
	store := newMemObjects()
	store.headErr = errors.New("connection reset")
	uploads := app.NewUploads(store, time.Minute, time.Minute, time.Now)
	tenant := uuid.New()
	key := domain.TempPhotoKey(tenant, uuid.New(), uuid.New(), "image/jpeg")

	_, err := uploads.Promote(context.Background(), tenant, key, time.Now())
	if err == nil || errors.Is(err, domain.ErrObjectInvalid) || errors.Is(err, domain.ErrObjectMissing) {
		t.Fatalf("a storage outage must not look like bad media, got %v", err)
	}
}

func TestPromoteRefusesKeysOutsideTheTenant(t *testing.T) {
	store := newMemObjects()
	uploads := app.NewUploads(store, time.Minute, time.Minute, time.Now)
	owner, intruder := uuid.New(), uuid.New()
	key := domain.TempPhotoKey(owner, uuid.New(), uuid.New(), "image/png")
	store.objects[key] = encodePNG(t)

	if _, err := uploads.Promote(context.Background(), intruder, key, time.Now()); err == nil {
		t.Fatal("another tenant's quarantine key must not be promoted")
	}
	if err := uploads.Discard(context.Background(), intruder, key); err == nil {
		t.Fatal("another tenant's object must not be discarded")
	}
	if _, ok := store.objects[key]; !ok {
		t.Fatal("foreign object was touched")
	}
}

func encodePNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 32, 20))
	for x := 0; x < 32; x++ {
		img.Set(x, 3, color.RGBA{R: 200, G: uint8(x * 7), B: 40, A: 255})
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// memObjects is an in-memory app.Store for quarantine tests.
type memObjects struct {
	mu      sync.Mutex
	objects map[string][]byte
	headErr error
}

func newMemObjects() *memObjects { return &memObjects{objects: map[string][]byte{}} }

func (m *memObjects) PresignPutURL(_ context.Context, key, _ string, _ int64, ttl time.Duration) (app.PresignPut, error) {
	return app.PresignPut{URL: "https://objects.test/" + key, ExpiresAt: time.Now().Add(ttl)}, nil
}

func (m *memObjects) PresignGetURL(_ context.Context, key string, ttl time.Duration) (app.PresignGet, error) {
	return app.PresignGet{URL: "https://objects.test/" + key, ExpiresAt: time.Now().Add(ttl)}, nil
}

func (m *memObjects) Head(_ context.Context, key string) (bool, string, int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.headErr != nil {
		return false, "", 0, m.headErr
	}
	raw, ok := m.objects[key]
	return ok, "", int64(len(raw)), nil
}

func (m *memObjects) Put(_ context.Context, req app.PutRequest) error {
	raw, err := io.ReadAll(req.Body)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.objects[req.Key] = raw
	return nil
}

func (m *memObjects) Get(_ context.Context, key string) (io.ReadCloser, string, int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	raw, ok := m.objects[key]
	if !ok {
		return nil, "", 0, errors.New("no such key")
	}
	return io.NopCloser(strings.NewReader(string(raw))), "", int64(len(raw)), nil
}

func (m *memObjects) Copy(_ context.Context, from, to string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.objects[to] = m.objects[from]
	return nil
}

func (m *memObjects) Delete(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.objects, key)
	return nil
}
