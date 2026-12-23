package capture

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"

	"recursiveai.org/go/oneplatform/internal/x11"
)

func TestConverter32(t *testing.T) {
	v := x11.Visual{Class: 4, RedMask: 0xff0000, GreenMask: 0x00ff00, BlueMask: 0x0000ff}
	c, err := newConverter(v, 32, false)
	if err != nil {
		t.Fatal(err)
	}
	dst := make([]byte, 8)
	// Little-endian pixels 0x00RRGGBB are bytes B, G, R, X.
	c.row(dst, []byte{0x30, 0x20, 0x10, 0, 0xff, 0x00, 0x80, 0xff})
	if want := []byte{0x30, 0x20, 0x10, 255, 0xff, 0, 0x80, 255}; !bytes.Equal(dst, want) {
		t.Fatalf("row = %x, want %x", dst, want)
	}
}

func TestConverter16(t *testing.T) {
	v := x11.Visual{Class: 4, RedMask: 0xf800, GreenMask: 0x07e0, BlueMask: 0x001f}
	c, err := newConverter(v, 16, false)
	if err != nil {
		t.Fatal(err)
	}
	dst := make([]byte, 4)
	c.row(dst, []byte{0xff, 0xff}) // white
	if want := []byte{255, 255, 255, 255}; !bytes.Equal(dst, want) {
		t.Fatalf("white = %x", dst)
	}
	if _, err := newConverter(v, 8, false); err == nil {
		t.Fatal("8 bits per pixel accepted")
	}
}

func pngBytes(w, h int) []byte {
	im := image.NewNRGBA(image.Rect(0, 0, w, h))
	im.Set(0, 0, color.NRGBA{R: 10, G: 20, B: 30, A: 255})
	var b bytes.Buffer
	png.Encode(&b, im)
	return b.Bytes()
}

func TestDecodePNG(t *testing.T) {
	img, err := decodePNG(pngBytes(3, 2))
	if err != nil {
		t.Fatal(err)
	}
	if img.Width != 3 || img.Height != 2 || img.Pix[0] != 30 || img.Pix[1] != 20 || img.Pix[2] != 10 || img.Pix[3] != 255 {
		t.Fatalf("image = %dx%d % x", img.Width, img.Height, img.Pix[:4])
	}
	var out bytes.Buffer
	if err := img.WritePNG(&out); err != nil {
		t.Fatal(err)
	}
}

func TestDecodePNGRefusesHugeSize(t *testing.T) {
	// A header that claims 60000 x 60000 pixels must be refused before any
	// pixel memory is allocated.
	b := pngBytes(1, 1)
	copy(b[16:], []byte{0, 0, 0xea, 0x60, 0, 0, 0xea, 0x60})
	if _, err := decodePNG(b); err == nil {
		t.Fatal("huge PNG accepted")
	}
}

func FuzzDecodePNG(f *testing.F) {
	f.Add(pngBytes(2, 2))
	f.Add([]byte("\x89PNG\r\n\x1a\n"))
	f.Fuzz(func(t *testing.T, b []byte) {
		if img, err := decodePNG(b); err == nil && len(img.Pix) != img.Width*img.Height*4 {
			t.Fatal("pixel buffer does not match the size")
		}
	})
}

func BenchmarkConvertRow(b *testing.B) {
	v := x11.Visual{Class: 4, RedMask: 0xff0000, GreenMask: 0x00ff00, BlueMask: 0x0000ff}
	c, _ := newConverter(v, 32, false)
	src, dst := make([]byte, 1920*4), make([]byte, 1920*4)
	b.SetBytes(int64(len(src)))
	b.ReportAllocs()
	for b.Loop() {
		c.row(dst, src)
	}
}
