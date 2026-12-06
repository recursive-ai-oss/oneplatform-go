//go:build windows

package windows

import (
	"testing"
	"unsafe"
)

// The system reads these structures by their byte layout; a field change that
// moves one breaks every call silently, so the sizes the SDK documents are
// pinned here (64-bit layout).
func TestShellStructSizes(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		t.Skip("layouts below are the 64-bit ones")
	}
	for name, got := range map[string][2]uintptr{
		"NOTIFYICONDATAW": {unsafe.Sizeof(NotifyIconData{}), 976},
		"INPUT":           {unsafe.Sizeof(Input{}), 40},
		"XINPUT_STATE":    {unsafe.Sizeof(XInputState{}), 16},
	} {
		if got[0] != got[1] {
			t.Errorf("%s is %d bytes, the SDK says %d", name, got[0], got[1])
		}
	}
	var d NotifyIconData
	if off := unsafe.Offsetof(d.Tip); off != 40 {
		t.Errorf("szTip at %d, want 40", off)
	}
	if off := unsafe.Offsetof(d.InfoTitle); off != 820 {
		t.Errorf("szInfoTitle at %d, want 820", off)
	}
}

func TestSetTextCuts(t *testing.T) {
	var b [8]uint16
	SetText(b[:], "abcdefghij")
	if FromUTF16(b[:]) != "abcdefg" || b[7] != 0 {
		t.Errorf("cut text = %q", FromUTF16(b[:]))
	}
	// A surrogate pair is never split: the 4-byte rune is dropped whole.
	SetText(b[:], "abcdef\U0001F600")
	if FromUTF16(b[:]) != "abcdef" {
		t.Errorf("split pair left %q", FromUTF16(b[:]))
	}
}

func TestInputEncoding(t *testing.T) {
	k := KeyInput(0x41, 0x1E, KEYEVENTF_KEYUP)
	if k.Type != INPUT_KEYBOARD || k.U[0] != 0x41|0x1E<<16|uint64(KEYEVENTF_KEYUP)<<32 {
		t.Errorf("key input %+v", k)
	}
	m := MouseInput(-1, 2, 120, MOUSEEVENTF_WHEEL)
	if m.U[0] != 0xFFFFFFFF|2<<32 || m.U[1] != 120|uint64(MOUSEEVENTF_WHEEL)<<32 {
		t.Errorf("mouse input %+v", m)
	}
}
