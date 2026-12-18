package servers

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"testing"
)

// halves returns a w×h image whose left half is red and right half is green.
func halves(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			if x < w/2 {
				img.Set(x, y, color.RGBA{255, 0, 0, 255})
			} else {
				img.Set(x, y, color.RGBA{0, 255, 0, 255})
			}
		}
	}
	return img
}

func encode(t *testing.T, img image.Image, format string) []byte {
	t.Helper()
	var buf bytes.Buffer
	var err error
	switch format {
	case "png":
		err = png.Encode(&buf, img)
	case "jpeg":
		err = jpeg.Encode(&buf, img, nil)
	case "gif":
		err = gif.Encode(&buf, img, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestNormalizeIconCropsAndScalesNonSquareToPNG(t *testing.T) {
	// The 200×100 input is cropped to its central 100×100 square: left half red, right half green.
	data := encode(t, halves(200, 100), "png")
	out, hash, err := normalizeIcon(data, "image/png")
	if err != nil {
		t.Fatal(err)
	}
	decoded, format, err := image.Decode(bytes.NewReader(out))
	if err != nil || format != "png" {
		t.Fatalf("output is not a PNG: format=%q err=%v", format, err)
	}
	if b := decoded.Bounds(); b.Dx() != 64 || b.Dy() != 64 {
		t.Fatalf("output size = %v, want 64x64", b)
	}
	left := color.NRGBAModel.Convert(decoded.At(0, 32)).(color.NRGBA)
	right := color.NRGBAModel.Convert(decoded.At(63, 32)).(color.NRGBA)
	if left.R < 250 || left.G > 5 || right.G < 250 || right.R > 5 {
		t.Fatalf("crop did not keep the centre: left=%v right=%v", left, right)
	}
	if len(hash) != 64 {
		t.Fatalf("hash = %q, want a SHA-256 hex digest", hash)
	}
	again, hashAgain, _ := normalizeIcon(data, "image/png")
	if hashAgain != hash || !bytes.Equal(again, out) {
		t.Fatal("the same input must encode to the same bytes and hash")
	}
}

func TestNormalizeIconAcceptsJPEGAndGIF(t *testing.T) {
	for _, format := range []string{"jpeg", "gif"} {
		t.Run(format, func(t *testing.T) {
			out, _, err := normalizeIcon(encode(t, halves(32, 48), format), "image/"+format)
			if err != nil {
				t.Fatal(err)
			}
			if b := mustDecode(t, out).Bounds(); b.Dx() != 64 || b.Dy() != 64 {
				t.Fatalf("output size = %v, want 64x64", b)
			}
		})
	}
}

func mustDecode(t *testing.T, data []byte) image.Image {
	t.Helper()
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func TestNormalizeIconRejectsInvalidInput(t *testing.T) {
	huge := encode(t, halves(maxIconSide+1, 1), "png") // header declares an oversized side
	cases := map[string]struct {
		data        []byte
		contentType string
	}{
		"declared type differs from content": {encode(t, halves(8, 8), "png"), "image/jpeg"},
		"not an image":                       {[]byte("hello"), "image/png"},
		"empty body":                         {nil, "image/gif"},
		"side above the decode bound":        {huge, "image/png"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, _, err := normalizeIcon(tc.data, tc.contentType)
			if !errors.Is(err, ErrInvalid) {
				t.Fatalf("err = %v, want ErrInvalid", err)
			}
		})
	}
}
