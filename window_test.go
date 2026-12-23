package oneplatform

import (
	"image"
	"image/color"
	"testing"

	"recursiveai.org/go/oneplatform/event"
)

// An event names its window, and the app finds it until it closes.
func TestWindowByID(t *testing.T) {
	app, err := New(WithBackend(BackendHeadless))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	w, err := app.NewWindow()
	if err != nil {
		t.Fatal(err)
	}
	var id event.WindowID
	for ev, ok := app.Next(); ok; ev, ok = app.Next() {
		id = ev.WindowID()
	}
	if app.Window(id) != w || app.Window(0) != nil {
		t.Errorf("window %d is %p, want %p", id, app.Window(id), w)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if app.Window(id) != nil {
		t.Error("a closed window is still found")
	}
}

// Icons are copied to straight-alpha bytes from whatever picture is given;
// pictures that cannot be an icon are left out.
func TestIconPictures(t *testing.T) {
	img := image.NewRGBA(image.Rect(5, 5, 7, 6))
	img.Set(5, 5, color.NRGBA{R: 200, A: 128})
	got := backendIcons([]image.Image{nil, image.NewRGBA(image.Rectangle{}), image.NewRGBA(image.Rect(0, 0, maxIconSide+1, 1)), img})
	if len(got) != 1 || got[0].Width != 2 || got[0].Height != 1 || len(got[0].RGBA) != 8 {
		t.Fatalf("icons %+v", got)
	}
	// Straight alpha keeps the colour; one step is lost to premultiplication.
	if r, a := got[0].RGBA[0], got[0].RGBA[3]; r < 199 || a != 128 {
		t.Errorf("first pixel red %d alpha %d", r, a)
	}
}

// The variables that choose the window system come from WithEnv.
func TestEnvOption(t *testing.T) {
	app, err := New(WithEnv(func(name string) string {
		if name == "ONEPLATFORM_BACKEND" {
			return "headless"
		}
		return ""
	}))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	if app.Backend() != BackendHeadless {
		t.Errorf("backend %v", app.Backend())
	}
}
