package app

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"

	"github.com/google/uuid"
	"golang.org/x/image/draw"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/media/domain"
)

const (
	// portraitSide is the side of a stored profile photo in pixels, enough
	// for the largest place it is shown at on a sharp screen.
	portraitSide = 512
	// minPortraitSide is the least that still shows a face.
	minPortraitSide = 64
)

// pictureSlots bounds how many photos and logos are decoded at once: one of
// 40 megapixels takes some 160 MB for a moment.
var pictureSlots = make(chan struct{}, 2)

// SaveUserPhoto makes the profile photo of a user out of the picture that was
// sent and stores it. It returns the key it stands under.
func (s *Uploads) SaveUserPhoto(ctx context.Context, tenantID, userID uuid.UUID, raw []byte) (string, error) {
	return s.savePicture(ctx, raw, portrait, "image/jpeg", func(id uuid.UUID) string {
		return domain.UserPhotoKey(tenantID, userID, id)
	})
}

// DeleteUserPhoto takes a profile photo out of the storage. One that is gone
// already is no error.
func (s *Uploads) DeleteUserPhoto(ctx context.Context, tenantID uuid.UUID, objectKey string) error {
	return s.deletePicture(ctx, objectKey, domain.CheckUserPhotoKey(tenantID, objectKey))
}

// savePicture stores what remake makes of the picture that was sent.
func (s *Uploads) savePicture(ctx context.Context, raw []byte, remake func([]byte) ([]byte, error), contentType string,
	keyFor func(id uuid.UUID) string) (string, error) {
	if s.store == nil {
		return "", domain.ErrStoreDisabled
	}
	picture, err := inTurn(ctx, func() ([]byte, error) { return remake(raw) })
	if err != nil {
		return "", err
	}
	id, err := s.newID()
	if err != nil {
		return "", err
	}
	key := keyFor(id)
	err = s.store.Put(ctx, PutRequest{Key: key, ContentType: contentType, Body: bytes.NewReader(picture), Size: int64(len(picture))})
	return key, err
}

func (s *Uploads) deletePicture(ctx context.Context, objectKey string, wrongKey error) error {
	if s.store == nil {
		return domain.ErrStoreDisabled
	}
	if wrongKey != nil {
		return wrongKey
	}
	return s.store.Delete(ctx, objectKey)
}

func inTurn(ctx context.Context, work func() ([]byte, error)) ([]byte, error) {
	select {
	case pictureSlots <- struct{}{}:
		defer func() { <-pictureSlots }()
		return work()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// portrait turns the picture upright, cuts the middle square and writes it
// anew as a small JPEG. Nothing else of the file survives: neither the place
// it was taken at nor anything hidden in it.
func portrait(raw []byte) ([]byte, error) {
	src, err := decodeImage(raw)
	if err != nil {
		return nil, domain.ErrPhotoInvalid.Wrap(err)
	}
	b := src.Bounds()
	side := min(b.Dx(), b.Dy())
	if side < minPortraitSide {
		return nil, domain.ErrPhotoInvalid.WithMessage("The photo must be at least 64 pixels wide and high.")
	}
	at := image.Pt(b.Min.X+(b.Dx()-side)/2, b.Min.Y+(b.Dy()-side)/2)
	size := min(side, portraitSide)
	square := image.NewRGBA(image.Rect(0, 0, size, size))
	// JPEG knows no transparency: what is see-through becomes white.
	draw.Draw(square, square.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.CatmullRom.Scale(square, square.Bounds(), src, image.Rectangle{Min: at, Max: at.Add(image.Pt(side, side))}, draw.Over, nil)
	var out bytes.Buffer
	if err := jpeg.Encode(&out, upright(square, exifOrientation(raw)), &jpeg.Options{Quality: 88}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// upright undoes how the camera was held, by the EXIF numbers 1 to 8.
func upright(src *image.RGBA, orientation int) *image.RGBA {
	if orientation < 2 || orientation > 8 {
		return src
	}
	size := src.Bounds().Size()
	right, bottom := size.X-1, size.Y-1
	if orientation >= 5 {
		size.X, size.Y = size.Y, size.X
	}
	out := image.NewRGBA(image.Rectangle{Max: size})
	for y := range size.Y {
		for x := range size.X {
			fx, fy := x, y
			switch orientation {
			case 2:
				fx = right - x
			case 3:
				fx, fy = right-x, bottom-y
			case 4:
				fy = bottom - y
			case 5:
				fx, fy = y, x
			case 6:
				fx, fy = y, bottom-x
			case 7:
				fx, fy = right-y, bottom-x
			case 8:
				fx, fy = right-y, x
			}
			out.SetRGBA(x, y, src.RGBAAt(fx, fy))
		}
	}
	return out
}

// exifOrientation reads how the camera was held out of a JPEG. Go's decoder
// leaves that to the caller. Anything unusual counts as upright.
func exifOrientation(jpg []byte) int {
	const upright = 1
	if len(jpg) < 4 || jpg[0] != 0xFF || jpg[1] != 0xD8 {
		return upright
	}
	for at := 2; at+4 <= len(jpg) && jpg[at] == 0xFF; {
		marker, size := jpg[at+1], int(binary.BigEndian.Uint16(jpg[at+2:]))
		if marker == 0xDA || size < 2 || at+2+size > len(jpg) {
			return upright // the picture itself begins, or the file is cut short
		}
		if body, ok := bytes.CutPrefix(jpg[at+4:at+2+size], []byte("Exif\x00\x00")); marker == 0xE1 && ok {
			return tiffOrientation(body)
		}
		at += 2 + size
	}
	return upright
}

func tiffOrientation(b []byte) int {
	const upright = 1
	if len(b) < 8 {
		return upright
	}
	var order binary.ByteOrder = binary.BigEndian
	if string(b[:2]) == "II" {
		order = binary.LittleEndian
	}
	dir := int64(order.Uint32(b[4:]))
	if dir+2 > int64(len(b)) {
		return upright
	}
	for i, n := int64(0), int64(order.Uint16(b[dir:])); i < n; i++ {
		entry := dir + 2 + i*12
		if entry+12 > int64(len(b)) {
			return upright
		}
		if order.Uint16(b[entry:]) == 0x0112 {
			return int(order.Uint16(b[entry+8:]))
		}
	}
	return upright
}
