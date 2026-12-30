package app_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/media/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/media/domain"
)

var (
	red    = color.RGBA{230, 20, 20, 255}
	green  = color.RGBA{20, 200, 20, 255}
	grey   = color.RGBA{128, 128, 128, 255}
	silver = color.RGBA{190, 190, 190, 255}
)

// scene is a wide picture whose middle square has a red corner at the top
// left and a green one at the top right. What lies beside it is cut off.
func scene(side int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, side*2, side))
	for y := range side {
		for x := range side * 2 {
			c := grey
			switch at := x - side/2; {
			case at < 0 || at >= side:
				c = silver
			case y < side/2 && at < side/2:
				c = red
			case y < side/2:
				c = green
			}
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

// withExif puts the orientation, and a secret, into a JPEG as cameras do.
func withExif(t *testing.T, img image.Image, orientation uint16) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	order := binary.ByteOrder(binary.BigEndian)
	tiff := []byte("MM\x00\x2a\x00\x00\x00\x08\x00\x01")
	if orientation%2 == 0 {
		order, tiff = binary.LittleEndian, []byte("II\x2a\x00\x08\x00\x00\x00\x01\x00")
	}
	entry := make([]byte, 12)
	order.PutUint16(entry, 0x0112)
	order.PutUint16(entry[2:], 3)
	order.PutUint32(entry[4:], 1)
	order.PutUint16(entry[8:], orientation)
	body := append(append([]byte("Exif\x00\x00"), tiff...), append(entry, []byte("SECRET PLACE")...)...)
	head := binary.BigEndian.AppendUint16([]byte{0xFF, 0xE1}, uint16(len(body)+2))
	raw := buf.Bytes()
	return append(append(append([]byte{}, raw[:2]...), append(head, body...)...), raw[2:]...)
}

func near(a color.Color, b color.RGBA) bool {
	r, g, bl, _ := a.RGBA()
	far := func(x uint32, y uint8) bool { d := int(x>>8) - int(y); return d > 25 || d < -25 }
	return !far(r, b.R) && !far(g, b.G) && !far(bl, b.B)
}

func TestSaveUserPhotoMakesAnUprightSquare(t *testing.T) {
	ctx, tenant, user := context.Background(), uuid.New(), uuid.New()
	store := newMemObjects()
	uploads := app.NewUploads(store, time.Minute, time.Minute, time.Now)
	const tl, tr, bl, br = 0, 1, 2, 3
	// Where the first pixel, and the last one of its row, are seen (EXIF 2.3).
	for orientation, seen := range map[uint16][2]int{
		1: {tl, tr}, 2: {tr, tl}, 3: {br, bl}, 4: {bl, br}, 5: {tl, bl}, 6: {tr, br}, 7: {br, tr}, 8: {bl, tl},
		0: {tl, tr}, 99: {tl, tr}, // what no camera writes
	} {
		key, err := uploads.SaveUserPhoto(ctx, tenant, user, withExif(t, scene(700), orientation))
		if err != nil || domain.CheckUserPhotoKey(tenant, key) != nil {
			t.Fatalf("orientation %d: %q, %v", orientation, key, err)
		}
		out := store.objects[key]
		photo, err := jpeg.Decode(bytes.NewReader(out))
		if err != nil || photo.Bounds().Size() != image.Pt(512, 512) {
			t.Fatalf("orientation %d: %v, %v", orientation, photo.Bounds(), err)
		}
		if bytes.Contains(out, []byte("SECRET")) || bytes.Contains(out, []byte("Exif")) {
			t.Errorf("orientation %d: the file keeps what the camera wrote", orientation)
		}
		corners := []color.Color{photo.At(20, 20), photo.At(490, 20), photo.At(20, 490), photo.At(490, 490)}
		for i, c := range corners {
			want := grey
			if i == seen[0] {
				want = red
			} else if i == seen[1] {
				want = green
			}
			if !near(c, want) {
				t.Errorf("orientation %d: corner %d is %v, want %v", orientation, i, c, want)
			}
		}
	}
}

func TestSaveUserPhotoTakesSmallAndTransparentPictures(t *testing.T) {
	store := newMemObjects()
	uploads := app.NewUploads(store, time.Minute, time.Minute, time.Now)
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 80, 100))); err != nil {
		t.Fatal(err)
	}
	key, err := uploads.SaveUserPhoto(context.Background(), uuid.New(), uuid.New(), buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	photo, err := jpeg.Decode(bytes.NewReader(store.objects[key]))
	if err != nil || photo.Bounds().Size() != image.Pt(80, 80) || !near(photo.At(40, 40), color.RGBA{255, 255, 255, 255}) {
		t.Errorf("a see-through picture of 80 pixels became %v %v, %v", photo.Bounds(), photo.At(40, 40), err)
	}
}

func TestSaveUserPhotoRefusals(t *testing.T) {
	ctx, tenant, user := context.Background(), uuid.New(), uuid.New()
	store := newMemObjects()
	uploads := app.NewUploads(store, time.Minute, time.Minute, time.Now)
	var small bytes.Buffer
	if err := png.Encode(&small, image.NewGray(image.Rect(0, 0, 63, 400))); err != nil {
		t.Fatal(err)
	}
	bomb := encodePNG(t)
	binary.BigEndian.PutUint32(bomb[16:], 60_000) // the width it says it has
	binary.BigEndian.PutUint32(bomb[20:], 60_000)
	whole := withExif(t, scene(100), 1)
	for name, raw := range map[string][]byte{
		"nothing": nil, "a script": []byte("<svg onload=alert(1)>"), "too small": small.Bytes(), "a bomb": bomb,
		"cut short": whole[:len(whole)/2], "only the marker": {0xFF, 0xD8, 0xFF},
	} {
		if key, err := uploads.SaveUserPhoto(ctx, tenant, user, raw); !errors.Is(err, domain.ErrPhotoInvalid) {
			t.Errorf("%s: %q, %v", name, key, err)
		}
	}
	if len(store.objects) != 0 {
		t.Errorf("%d refused pictures were stored", len(store.objects))
	}
	if _, err := app.NewUploads(nil, 0, 0, time.Now).SaveUserPhoto(ctx, tenant, user, whole); !errors.Is(err, domain.ErrStoreDisabled) {
		t.Errorf("without a storage: %v", err)
	}
	// Only profile photos of the company can be deleted this way.
	for _, key := range []string{domain.UserPhotoKey(uuid.New(), user, uuid.New()), domain.PhotoKey(tenant, user, "image/jpeg", time.Now()), "tenants/" + tenant.String() + "/users/../photo/../x"} {
		if err := uploads.DeleteUserPhoto(ctx, tenant, key); !errors.Is(err, domain.ErrObjectInvalid) {
			t.Errorf("deleting %s: %v", key, err)
		}
	}
	if err := uploads.DeleteUserPhoto(ctx, tenant, domain.UserPhotoKey(tenant, user, uuid.New())); err != nil {
		t.Errorf("deleting a photo that is gone: %v", err)
	}
}
