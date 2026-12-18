package servers

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strings"

	_ "image/gif"  // registers the decoder for image.Decode
	_ "image/jpeg" // registers the decoder for image.Decode
)

const (
	iconSize    = 64
	maxIconSide = 2048 // bounds decoder memory for small files that declare huge dimensions
)

// normalizeIcon center-crops a PNG, JPEG or GIF to a square, scales it to 64x64 and re-encodes it as PNG.
func normalizeIcon(data []byte, contentType string) ([]byte, string, error) {
	want := strings.TrimPrefix(contentType, "image/")
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || format != want {
		return nil, "", fmt.Errorf("%w: icon must be a %s image", ErrInvalid, want)
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > maxIconSide || cfg.Height > maxIconSide {
		return nil, "", fmt.Errorf("%w: icon sides must be between 1 and %d pixels", ErrInvalid, maxIconSide)
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, "", fmt.Errorf("%w: decode icon: %v", ErrInvalid, err)
	}
	b := src.Bounds()
	side := min(b.Dx(), b.Dy())
	x, y := b.Min.X+(b.Dx()-side)/2, b.Min.Y+(b.Dy()-side)/2
	crop := image.Rect(x, y, x+side, y+side)

	var buf bytes.Buffer
	if err := png.Encode(&buf, scaleSquare(src, crop)); err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(buf.Bytes())
	return buf.Bytes(), hex.EncodeToString(sum[:]), nil
}

// scaleSquare averages each destination cell's source region (box filter). Upscaled sources reuse one pixel per cell.
func scaleSquare(src image.Image, crop image.Rectangle) *image.NRGBA {
	dst := image.NewNRGBA(image.Rect(0, 0, iconSize, iconSize))
	side := crop.Dx()
	for dy := range iconSize {
		y0, y1 := span(crop.Min.Y, side, dy)
		for dx := range iconSize {
			x0, x1 := span(crop.Min.X, side, dx)
			var r, g, b, a, n uint64
			for y := y0; y < y1; y++ {
				for x := x0; x < x1; x++ {
					pr, pg, pb, pa := src.At(x, y).RGBA() // premultiplied 16-bit
					r, g, b, a, n = r+uint64(pr), g+uint64(pg), b+uint64(pb), a+uint64(pa), n+1
				}
			}
			if a == 0 {
				continue
			}
			// Weighting by alpha keeps transparent pixels from darkening the edges.
			dst.SetNRGBA(dx, dy, color.NRGBA{
				R: uint8(r * 0xffff / a >> 8), G: uint8(g * 0xffff / a >> 8), B: uint8(b * 0xffff / a >> 8),
				A: uint8(a / n >> 8),
			})
		}
	}
	return dst
}

// span returns the source pixels [lo, hi) feeding destination cell i.
func span(origin, side, i int) (int, int) {
	lo := origin + i*side/iconSize
	hi := origin + (i+1)*side/iconSize
	if hi <= lo {
		hi = lo + 1
	}
	return lo, hi
}
