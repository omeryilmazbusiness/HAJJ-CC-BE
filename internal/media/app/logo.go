package app

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"

	"github.com/google/uuid"
	"golang.org/x/image/draw"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/media/domain"
)

const (
	// logoSide is the side of a stored logo in pixels, logoMark the room for
	// the mark itself: a quiet margin keeps it readable at small sizes.
	logoSide = 512
	logoMark = 416
	// logoWork is the side that a larger picture is brought down to first.
	logoWork = 1024
	// logoNoise is how far two colours of a plain ground may lie apart. JPEG
	// never keeps one exactly.
	logoNoise = 24
)

var (
	paper = color.RGBA{R: 255, G: 255, B: 255, A: 255}
	night = color.RGBA{R: 11, G: 22, B: 38, A: 255}
)

// SaveLogo makes the logo of a contractor out of the picture that was sent
// and stores it. It returns the key it stands under.
func (s *Uploads) SaveLogo(ctx context.Context, tenantID, contractorID uuid.UUID, raw []byte) (string, error) {
	return s.savePicture(ctx, raw, logo, "image/png", func(id uuid.UUID) string {
		return domain.ContractorLogoKey(tenantID, contractorID, id)
	})
}

// DeleteLogo takes a logo out of the storage. One that is gone already is no
// error.
func (s *Uploads) DeleteLogo(ctx context.Context, tenantID uuid.UUID, objectKey string) error {
	return s.deletePicture(ctx, objectKey, domain.CheckContractorLogoKey(tenantID, objectKey))
}

// logo writes the picture anew as a square PNG that reads well everywhere:
// the whole mark in the middle, without the empty border around it, on its
// own ground. One without a ground gets a white one, or a dark one when the
// mark itself is light.
func logo(raw []byte) ([]byte, error) {
	src, err := decodeImage(raw)
	if err != nil {
		return nil, domain.ErrLogoInvalid.Wrap(err)
	}
	b := src.Bounds()
	if max(b.Dx(), b.Dy()) < 64 || min(b.Dx(), b.Dy()) < 16 {
		return nil, domain.ErrLogoInvalid.WithMessage("The logo must be at least 64 pixels wide or high.")
	}
	w, h := within(b.Dx(), b.Dy(), min(logoWork, max(b.Dx(), b.Dy())))
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(img, img.Bounds(), src, b, draw.Src, nil)
	img = upright(img, exifOrientation(raw))

	ground, mark, room := groundOf(img)
	if mark.Empty() {
		return nil, domain.ErrLogoInvalid.WithMessage("The logo is empty: the picture has one colour only.")
	}
	out := image.NewRGBA(image.Rect(0, 0, logoSide, logoSide))
	draw.Draw(out, out.Bounds(), image.NewUniform(ground), image.Point{}, draw.Src)
	w, h = within(mark.Dx(), mark.Dy(), room)
	at := image.Pt((logoSide-w)/2, (logoSide-h)/2)
	draw.CatmullRom.Scale(out, image.Rectangle{Min: at, Max: at.Add(image.Pt(w, h))}, img, mark, draw.Over, nil)
	var buf bytes.Buffer
	if err := png.Encode(&buf, out); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// within fits a width and a height into a square, keeping their proportion.
func within(w, h, side int) (int, int) {
	if w >= h {
		return side, max(1, h*side/w)
	}
	return max(1, w*side/h), side
}

// groundOf tells what lies behind the mark, where the mark is, and how much
// room it gets. A picture that fills everything, such as a photo, is shown
// whole.
func groundOf(img *image.RGBA) (color.RGBA, image.Rectangle, int) {
	b := img.Bounds()
	corners := [4]color.RGBA{
		img.RGBAAt(0, 0), img.RGBAAt(b.Max.X-1, 0), img.RGBAAt(0, b.Max.Y-1), img.RGBAAt(b.Max.X-1, b.Max.Y-1),
	}
	var clear, solid, light int
	for y := range b.Max.Y {
		for x := range b.Max.X {
			c := img.RGBAAt(x, y)
			switch {
			case c.A < 16:
				clear++
			case c.A > 200:
				solid++
				light += (299*int(c.R) + 587*int(c.G) + 114*int(c.B)) / 1000
			}
		}
	}
	if clear*100 >= b.Max.X*b.Max.Y { // rounded corners alone are less
		mark := bounds(img, func(c color.RGBA) bool { return c.A >= 16 })
		if solid > 0 && light/solid > 170 {
			return night, mark, logoMark
		}
		return paper, mark, logoMark
	}
	for _, c := range corners[1:] {
		if !alike(c, corners[0]) {
			return paper, b, logoSide
		}
	}
	ground := corners[0]
	if ground.A < 255 {
		ground = paper
	}
	return ground, bounds(img, func(c color.RGBA) bool { return !alike(c, corners[0]) }), logoMark
}

func alike(a, b color.RGBA) bool {
	near := func(x, y uint8) bool { return max(x, y)-min(x, y) <= logoNoise }
	return near(a.R, b.R) && near(a.G, b.G) && near(a.B, b.B) && near(a.A, b.A)
}

// bounds is the smallest rectangle around the pixels that belong.
func bounds(img *image.RGBA, belongs func(color.RGBA) bool) image.Rectangle {
	b := img.Bounds()
	left, top, right, bottom := b.Max.X, b.Max.Y, 0, 0
	for y := range b.Max.Y {
		for x := range b.Max.X {
			if belongs(img.RGBAAt(x, y)) {
				left, top, right, bottom = min(left, x), min(top, y), max(right, x+1), max(bottom, y+1)
			}
		}
	}
	return image.Rect(left, top, max(left, right), max(top, bottom))
}
