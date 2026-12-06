//go:build linux

package wl

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"testing"
)

// TestCaptureFrame writes the client-side frame, active above and inactive
// maximized below, to the PNG named by ONEPLATFORM_FRAME_PNG, for looking at.
func TestCaptureFrame(t *testing.T) {
	path := os.Getenv("ONEPLATFORM_FRAME_PNG")
	if path == "" {
		t.Skip("ONEPLATFORM_FRAME_PNG not set")
	}
	const w, h = 360, 100
	out := image.NewNRGBA(image.Rect(0, 0, w, 2*h))
	for n, c := range []struct {
		active, maxed, hot bool
		title              string
	}{
		{true, false, false, "Active window title"},
		{false, true, true, "Inactive, maximized, close hover"},
	} {
		pix := make([]byte, w*4*h)
		for i := range pix {
			pix[i] = 0xff
		}
		drawFrame(pix, w*4, w, h, 1, c.active, c.maxed, c.hot, c.title)
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				p := pix[y*w*4+x*4:] // wl_shm argb8888, little endian: B G R A
				out.Set(x, n*h+y, color.NRGBA{R: p[2], G: p[1], B: p[0], A: p[3]})
			}
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, out); err != nil {
		t.Fatal(err)
	}
}
