package oneplatform_test

import (
	"context"
	"os"
	"strconv"
	"testing"
	"time"

	"recursiveai.org/go/oneplatform"
	"recursiveai.org/go/oneplatform/capture"
	"recursiveai.org/go/oneplatform/event"
	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
	"recursiveai.org/go/oneplatform/sysinput"
)

// Drags the window's right edge with the real pointer and takes pictures while
// the button is still held, inside the system's size loop. The frame is green
// with a white bar along its right side, so a picture shows whether it was
// drawn again for the new size. It moves the pointer, so it runs only when
// ONEPLATFORM_DRAG=1.
func TestContentIsDrawnDuringAnEdgeDrag(t *testing.T) {
	if os.Getenv("ONEPLATFORM_DRAG") != "1" {
		t.Skip("set ONEPLATFORM_DRAG=1 on a desktop nobody is using")
	}
	app, err := oneplatform.New()
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	w, err := app.NewWindow(oneplatform.WithTitle("drag test"), oneplatform.WithSize(400, 300))
	if err != nil {
		t.Fatal(err)
	}
	draw := func() {
		pw, ph := w.PixelSize()
		frame := solid(pw, ph, [4]byte{0, 200, 0, 255})
		for y := range ph {
			for x := max(pw-20, 0); x < pw; x++ {
				copy(frame.Pix[y*frame.Stride+x*4:], []byte{255, 255, 255, 255})
			}
		}
		if err := w.Present(frame); err != nil {
			t.Error(err)
		}
	}
	resizes := 0
	w.SetResizeHandler(func(event.Resize) { resizes++; draw() })
	pump := func(d time.Duration) {
		for end := time.Now().Add(d); time.Now().Before(end); {
			app.Poll()
			time.Sleep(10 * time.Millisecond)
		}
	}
	if err := w.MoveTo(150, 150); err != nil {
		t.Fatal(err)
	}
	_ = w.Activate("")
	pump(time.Second)
	draw()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	in, err := sysinput.Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	x, y := w.Position()
	pw, ph := w.PixelSize()
	// In the resize border, which lies outside the client area.
	gx, gy := x+pw+3, y+ph/2
	if err := in.MoveTo(ctx, gx, gy); err != nil {
		t.Fatal(err)
	}
	pump(200 * time.Millisecond)
	hwnd := uintptr(w.NativeHandle().Window)
	if at := w32.WindowFromPoint(w32.Point{X: int32(gx), Y: int32(gy)}); at != hwnd {
		t.Fatalf("the window under the pointer is %#x, not the test's %#x", at, hwnd)
	}
	if err := in.Button(ctx, event.ButtonLeft, true); err != nil {
		t.Fatal(err)
	}
	defer in.Button(context.Background(), event.ButtonLeft, false)
	// A size loop that stopped the program would stop this goroutine too: let
	// the button go from another one.
	guard := time.AfterFunc(20*time.Second, func() { in.Button(context.Background(), event.ButtonLeft, false) })
	defer guard.Stop()
	resizes = 0
	for step := 1; step <= 12; step++ {
		if err := in.MoveTo(ctx, gx+25*step, gy); err != nil {
			t.Fatal(err)
		}
		pump(150 * time.Millisecond)
		if step%4 != 0 {
			continue
		}
		nw, nh := w.PixelSize()
		if nw < pw+25*step-10 {
			t.Fatalf("step %d: the window is %d wide, was %d: the edge is not being dragged", step, nw, pw)
		}
		img, err := capture.CaptureRect(ctx, imageRect(x, y, nw, nh))
		if err != nil {
			t.Fatal(err)
		}
		savePicture(t, "drag-"+strconv.Itoa(step), img)
		at := func(px int) [3]byte {
			i := 4 * (img.Width*(img.Height/2) + px)
			return [3]byte(img.Pix[i : i+3])
		}
		if bar, body := at(nw-10), at(nw-40); bar != [3]byte{255, 255, 255} || body != [3]byte{0, 200, 0} {
			t.Errorf("step %d, held: at the new edge %v, inside it %v (blue, green, red); want white and green", step, bar, body)
		}
	}
	if resizes < 6 {
		t.Errorf("%d resizes arrived while the button was held", resizes)
	}
}
