package oneplatform_test

import (
	"context"
	"testing"
	"time"

	"recursiveai.org/go/oneplatform"
	"recursiveai.org/go/oneplatform/capture"
	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

// solid is a frame of one premultiplied colour, blue first.
func solid(w, h int, bgra [4]byte) oneplatform.Frame {
	pix := make([]byte, w*h*4)
	for i := 0; i < len(pix); i += 4 {
		copy(pix[i:], bgra[:])
	}
	return oneplatform.Frame{Pix: pix, Width: w, Height: h, Stride: w * 4}
}

// A half clear window over an opaque one of the test's own, read back from the
// screen.
func TestTransparentWindowBlends(t *testing.T) {
	app, err := oneplatform.New()
	if err != nil {
		t.Skipf("no window station: %v", err)
	}
	defer app.Close()
	// The system's frame cannot be blended, so the program is to draw it.
	framed, err := app.NewWindow(oneplatform.WithTransparent(true))
	if err != nil {
		t.Fatal(err)
	}
	if !framed.Transparent() || framed.Decoration() != oneplatform.FrameClient {
		t.Errorf("transparent %v, decoration %v", framed.Transparent(), framed.Decoration())
	}
	framed.Close()
	open := func(transparent bool) *oneplatform.Window {
		w, err := app.NewWindow(oneplatform.WithDecorations(oneplatform.DecorationsNone), oneplatform.WithSize(300, 200),
			oneplatform.WithTransparent(transparent))
		if err != nil {
			t.Fatal(err)
		}
		if w.Transparent() != transparent {
			t.Errorf("Transparent() = %v", w.Transparent())
		}
		if err := w.MoveTo(200, 200); err != nil {
			t.Fatal(err)
		}
		if err := w.SetKeepAbove(true); err != nil {
			t.Fatal(err)
		}
		return w
	}
	behind := open(false)
	front := open(true)
	pw, ph := front.PixelSize()
	// Red behind; in front, green at half strength on the left and nothing on
	// the right.
	frame := solid(pw, ph, [4]byte{0, 128, 0, 128})
	for y := range ph {
		clear(frame.Pix[y*frame.Stride+pw/2*4 : (y+1)*frame.Stride])
	}
	var left, right [3]byte
	// The loop ends with the first right picture; the limit is there so that a
	// window that never blends fails.
	looks, start := 0, time.Now()
	for ; looks < 3 || time.Since(start) < 30*time.Second; looks++ {
		// Keeping above does not order two windows that both do: something that
		// raises the one behind would hide the one in front, so raise it again.
		if err := front.SetKeepAbove(true); err != nil {
			t.Fatal(err)
		}
		if err := behind.Present(solid(pw, ph, [4]byte{0, 0, 255, 255})); err != nil {
			t.Fatal(err)
		}
		if err := front.Present(frame); err != nil {
			t.Fatal(err)
		}
		app.Poll()
		time.Sleep(200 * time.Millisecond)
		x, y := front.Position()
		img, err := capture.CaptureRect(context.Background(), imageRect(x, y, pw, ph))
		if err != nil {
			t.Fatal(err)
		}
		at := func(px int) [3]byte {
			i := 4 * (ph/2*img.Width + px)
			return [3]byte(img.Pix[i : i+3])
		}
		left, right = at(pw/4), at(3*pw/4)
		near := func(v, want byte) bool { return int(v)-int(want) < 8 && int(want)-int(v) < 8 }
		if near(left[1], 128) && near(left[2], 127) && near(right[1], 0) && near(right[2], 255) {
			savePicture(t, "transparent", img)
			return
		}
	}
	t.Errorf("screen (blue, green, red) after %d looks in %v: left %v, want half green over red; right %v, want red",
		looks, time.Since(start), left, right)
	// Which of the two is on top, for the next reading of this.
	at, names := 0, map[uintptr]string{uintptr(behind.NativeHandle().Window): "behind", uintptr(front.NativeHandle().Window): "front"}
	w32.EnumWindows(func(h uintptr) bool {
		if name := names[h]; name != "" {
			t.Logf("%s is number %d from the top, visible %v, cloaked %v", name, at, w32.IsWindowVisible(h), w32.IsCloaked(h))
		}
		at++
		return true
	})
}
