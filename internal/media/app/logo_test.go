package app_test

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/media/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/media/domain"
)

var (
	white  = color.RGBA{255, 255, 255, 255}
	navy   = color.RGBA{11, 22, 38, 255}
	nobody = color.RGBA{}
)

// picture is a ground with one block of colour in it.
func picture(w, h int, ground color.RGBA, block image.Rectangle, c color.RGBA) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Bounds(), image.NewUniform(ground), image.Point{}, draw.Src)
	draw.Draw(img, block, image.NewUniform(c), image.Point{}, draw.Src)
	return img
}

func TestSaveLogo(t *testing.T) {
	ctx, tenant, firm := context.Background(), uuid.New(), uuid.New()
	store := newMemObjects()
	uploads := app.NewUploads(store, time.Minute, time.Minute, time.Now)
	save := func(raw []byte) (image.Image, error) {
		key, err := uploads.SaveLogo(ctx, tenant, firm, raw)
		if err != nil {
			return nil, err
		}
		if err := domain.CheckContractorLogoKey(tenant, key); err != nil {
			t.Fatal(err)
		}
		return png.Decode(bytes.NewReader(store.objects[key]))
	}
	encode := func(img image.Image) []byte {
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	yellow := color.RGBA{250, 220, 60, 255}
	corner := image.Rect(10, 10, 210, 110) // twice as wide as high, far from the middle

	for name, c := range map[string]struct {
		raw          []byte
		ground, mark color.RGBA
	}{
		"dark without a ground":     {encode(picture(900, 600, nobody, corner, red)), white, red},
		"light without a ground":    {encode(picture(900, 600, nobody, corner, yellow)), navy, yellow},
		"on a ground of its own":    {encode(picture(900, 600, green, corner, red)), green, red},
		"a JPEG, noise and all":     {withExif(t, picture(900, 600, white, corner, red), 1), white, red},
		"larger than what is kept":  {encode(picture(3000, 2000, white, image.Rect(100, 100, 2100, 1100), red)), white, red},
		"smaller than what is kept": {encode(picture(100, 30, white, image.Rect(10, 10, 30, 20), red)), white, red},
	} {
		img, err := save(c.raw)
		if err != nil || img.Bounds().Size() != image.Pt(512, 512) {
			t.Errorf("%s: %v", name, err)
			continue
		}
		// The mark is centred, as wide as its room and half as high.
		for at, want := range map[image.Point]color.RGBA{
			{X: 5, Y: 5}: c.ground, {X: 256, Y: 256}: c.mark, {X: 65, Y: 256}: c.mark, {X: 446, Y: 256}: c.mark,
			{X: 30, Y: 256}: c.ground, {X: 256, Y: 170}: c.mark, {X: 256, Y: 130}: c.ground, {X: 256, Y: 380}: c.ground,
		} {
			if got := img.At(at.X, at.Y); !near(got, want) {
				t.Errorf("%s: %v is %v, want %v", name, at, got, want)
			}
		}
	}

	// A camera that was held upright: the wide mark becomes a high one.
	if img, err := save(withExif(t, picture(900, 600, white, corner, red), 6)); err != nil || !near(img.At(256, 65), red) || !near(img.At(100, 256), white) {
		t.Errorf("a turned picture: %v", err)
	}
	// What fills the picture is shown whole.
	full := picture(400, 200, red, image.Rect(200, 0, 400, 200), green)
	if img, err := save(encode(full)); err != nil || !near(img.At(3, 256), red) || !near(img.At(508, 256), green) || !near(img.At(256, 20), white) {
		t.Errorf("a picture without a ground: %v", err)
	}

	before := len(store.objects)
	for name, raw := range map[string][]byte{
		"an SVG": []byte("<svg/>"), "one colour": encode(picture(200, 200, white, image.Rectangle{}, red)),
		"nothing to see": encode(picture(200, 200, nobody, image.Rectangle{}, red)), "too small": encode(picture(63, 63, white, image.Rect(5, 5, 50, 50), red)),
		"a line": encode(picture(600, 9, white, image.Rect(5, 2, 50, 5), red)),
	} {
		if _, err := save(raw); !errors.Is(err, domain.ErrLogoInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(store.objects) != before {
		t.Error("a refused picture was stored")
	}
	if err := uploads.DeleteLogo(ctx, tenant, domain.UserPhotoKey(tenant, firm, uuid.New())); !errors.Is(err, domain.ErrObjectInvalid) {
		t.Errorf("a profile photo is no logo: %v", err)
	}
}
