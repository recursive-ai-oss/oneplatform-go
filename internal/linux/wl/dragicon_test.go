//go:build linux

package wl

import (
	"image"
	"testing"

	"recursiveai.org/go/oneplatform/internal/wayland"
)

// wl_data_device.start_drag takes the surface drawn under the pointer.
func TestDragPicture(t *testing.T) {
	s, d, w, ctx := dragDisplay(t)
	if err := d.Roundtrip(ctx); err != nil {
		t.Fatal(err)
	}
	d.Seat().pressSerial = 4
	w.SetDragPicture(image.NewRGBA(image.Rect(0, 0, 20, 10)), image.Pt(2, 3))
	if !w.StartDrag(map[string][]byte{"text/plain": nil}, wayland.DataDeviceManagerDndActionCopy, func(wayland.DataDeviceManagerDndAction) {}) {
		t.Fatal("no drag")
	}
	icon := &d.Seat().source.icon
	if icon.surf == nil || icon.ring.width != 20 || icon.ring.height != 10 {
		t.Fatalf("%+v", icon)
	}
	if err := d.Roundtrip(ctx); err != nil {
		t.Fatal(err)
	}
	s.expect(t, ctx, "offer text/plain", "source actions 1", "start_drag serial 4", "with a picture")
	w.CancelDrag()
	if icon.surf != nil {
		t.Fatal("the picture outlives the drag")
	}
}
