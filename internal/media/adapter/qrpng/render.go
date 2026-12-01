// Package qrpng renders QR label PNGs.
package qrpng

import (
	"fmt"

	qrcode "github.com/skip2/go-qrcode"
)

// Renderer encodes scan payloads as PNG.
type Renderer struct {
	Size int // pixels; 0 → 256
}

// PNG returns a QR code image for payload.
func (r Renderer) PNG(payload string) ([]byte, error) {
	size := r.Size
	if size <= 0 {
		size = 256
	}
	png, err := qrcode.Encode(payload, qrcode.Medium, size)
	if err != nil {
		return nil, fmt.Errorf("encode qr: %w", err)
	}
	return png, nil
}
