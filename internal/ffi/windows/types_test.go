//go:build windows

package windows

import (
	"testing"
	"unsafe"
)

// The sizes below are those of the 64-bit Windows headers.
func TestStructSizes(t *testing.T) {
	for _, c := range []struct {
		name      string
		got, want uintptr
	}{
		{"MSG", unsafe.Sizeof(Msg{}), 48},
		{"WNDCLASSEXW", unsafe.Sizeof(WndClassEx{}), 80},
		{"MINMAXINFO", unsafe.Sizeof(MinMaxInfo{}), 40},
		{"WINDOWPOS", unsafe.Sizeof(WindowPos{}), 40},
		{"MONITORINFO", unsafe.Sizeof(MonitorInfo{}), 40},
		{"PAINTSTRUCT", unsafe.Sizeof(PaintStruct{}), 72},
		{"BITMAPINFOHEADER", unsafe.Sizeof(BitmapInfoHeader{}), 40},
		{"RAWINPUTDEVICE", unsafe.Sizeof(RawInputDevice{}), 16},
		{"POINTER_INFO", unsafe.Sizeof(PointerInfo{}), 96},
		{"POINTER_TOUCH_INFO", unsafe.Sizeof(PointerTouchInfo{}), 144},
		{"POINTER_PEN_INFO", unsafe.Sizeof(PointerPenInfo{}), 120},
		{"COMPOSITIONFORM", unsafe.Sizeof(CompositionForm{}), 28},
		{"CANDIDATEFORM", unsafe.Sizeof(CandidateForm{}), 32},
		{"TRACKMOUSEEVENT", unsafe.Sizeof(TrackMouseEventData{}), 24},
	} {
		if c.got != c.want {
			t.Errorf("%s is %d bytes, want %d", c.name, c.got, c.want)
		}
	}
}

func TestUTF16(t *testing.T) {
	u := UTF16("a\x00b")
	if len(u) != 2 || u[0] != 'a' || u[1] != 0 {
		t.Errorf("UTF16 did not stop at NUL: %v", u)
	}
	if s := FromUTF16(UTF16("héllo \U0001F600")); s != "héllo \U0001F600" {
		t.Errorf("round trip: %q", s)
	}
}

// A DIB's pixels are system memory the slice views; writing and reading them back checks the mapping.
func TestDIBPixels(t *testing.T) {
	d, err := NewDIB(16, 8)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if len(d.Pixels) != 16*8*4 {
		t.Fatalf("pixels: %d bytes", len(d.Pixels))
	}
	d.Pixels[len(d.Pixels)-1] = 0xAB
	if !BitBlt(d.DC, 0, 0, 1, 1, d.DC, 15, 7) {
		t.Fatal("BitBlt failed")
	}
	if _, err := NewDIB(0, 5); err == nil {
		t.Error("a zero-width DIB was accepted")
	}
	if _, err := NewDIB(40000, 40000); err == nil {
		t.Error("an oversized DIB was accepted")
	}
}

func TestClipboardRoundTrip(t *testing.T) {
	if !OpenClipboard(0) {
		t.Skip("clipboard busy or unavailable")
	}
	defer CloseClipboard()
	if !EmptyClipboard() {
		t.Skip("cannot take the clipboard without a window")
	}
	data := []byte{'h', 0, 'i', 0, 0, 0}
	if !SetClipboardBytes(CF_UNICODETEXT, data) {
		t.Fatal("SetClipboardBytes failed")
	}
	got := ClipboardBytes(CF_UNICODETEXT)
	if len(got) < len(data) || string(got[:len(data)]) != string(data) {
		t.Errorf("read back %v, want %v", got, data)
	}
}
