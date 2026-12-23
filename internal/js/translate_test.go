package jsbackend

import (
	"math"
	"testing"
	"unicode/utf8"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/gamepad"
	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/keys"
	"recursiveai.org/go/oneplatform/placement"
)

func TestWheelNotches(t *testing.T) {
	for _, c := range []struct {
		dx, dy, wx, wy float64
		mode           int
	}{
		{0, 100, 0, -1, 0}, // scroll down one notch: Chrome reports deltaY 100
		{300, 0, 3, 0, 0},  // right
		{0, -200, 0, 2, 0}, // up two notches
		{0, 3, 0, -3, 1},   // lines
		{0, 1, 0, -10, 2},  // pages are ten lines
		{math.NaN(), math.Inf(1), 0, 0, 0},
	} {
		x, y := wheelNotches(c.dx, c.dy, c.mode)
		if x != float32(c.wx) || y != float32(c.wy) {
			t.Errorf("wheelNotches(%v, %v, %d) = %v, %v; want %v, %v", c.dx, c.dy, c.mode, x, y, c.wx, c.wy)
		}
	}
}

func TestTextInputHints(t *testing.T) {
	mode, typ, hint, ac := textInputHints(2, 6, true)
	if mode != "decimal" || typ != "text" || hint != "enter" || ac != "on" {
		t.Errorf("got %q %q %q %q", mode, typ, hint, ac)
	}
	if _, typ, _, _ := textInputHints(5, 0, false); typ != "password" {
		t.Errorf("password type = %q", typ)
	}
	if mode, _, hint, ac := textInputHints(99, 99, false); mode != "" || hint != "" || ac != "off" {
		t.Errorf("out-of-range values must fall back to defaults, got %q %q %q", mode, hint, ac)
	}
}

func TestClipTextKeepsUTF8(t *testing.T) {
	s := "aé日😀"
	for n := 0; n <= len(s); n++ {
		if got := clipText(s, n); !utf8.ValidString(got) || len(got) > n {
			t.Fatalf("clipText(%q, %d) = %q", s, n, got)
		}
	}
}

func std(buttons map[int]float64, axes ...float64) padSnapshot {
	s := padSnapshot{Index: 0, Connected: true, ID: "Pad (STANDARD)", Mapping: "standard", Axes: axes}
	s.Buttons = make([]padButton, 17)
	for i, v := range buttons {
		s.Buttons[i] = padButton{Pressed: v > 0.5, Value: v}
	}
	return s
}

func TestPadEvents(t *testing.T) {
	ps := newPadSet(0, 0)
	evs := ps.poll([]padSnapshot{std(nil, 0, 0, 0, 0)})
	if len(evs) != 1 || evs[0] != (event.GamepadConnected{Pad: 0, Name: "Pad (STANDARD)"}) {
		t.Fatalf("connect: %#v", evs)
	}
	if evs := ps.poll([]padSnapshot{std(nil, 0, 0, 0, 0)}); len(evs) != 0 {
		t.Fatalf("an unchanged pad must raise nothing: %#v", evs)
	}
	evs = ps.poll([]padSnapshot{std(map[int]float64{0: 1, 6: 0.75}, 0.5, 0, 0, 0)})
	want := []event.Event{
		event.GamepadButton{Pad: 0, Button: gamepad.South, Down: true},
		event.GamepadAxis{Pad: 0, Axis: gamepad.LeftX, Value: 0.5},
		event.GamepadAxis{Pad: 0, Axis: gamepad.LeftTrigger, Value: 0.75},
	}
	if len(evs) != len(want) {
		t.Fatalf("change: %#v", evs)
	}
	for i := range want {
		if evs[i] != want[i] {
			t.Errorf("event %d = %#v, want %#v", i, evs[i], want[i])
		}
	}
	if p, ok := ps.info(0); !ok || !p.Mapped || p.CanRumble {
		t.Errorf("info = %+v %v", p, ok)
	}
	evs = ps.poll(nil)
	if len(evs) != 1 || evs[0] != (event.GamepadDisconnected{Pad: 0}) {
		t.Fatalf("disconnect: %#v", evs)
	}
	if _, ok := ps.info(0); ok {
		t.Error("pad still known after disconnect")
	}
}

func TestPadNonStandardIsUnmapped(t *testing.T) {
	ps := newPadSet(0, 0)
	s := padSnapshot{Index: 2, Connected: true, ID: "Odd", Buttons: make([]padButton, 4), Axes: []float64{0, 0}}
	ps.poll([]padSnapshot{s})
	if p, ok := ps.info(2); !ok || p.Mapped || p.Name != "Odd" {
		t.Errorf("info = %+v %v", p, ok)
	}
}

func TestPadDeviceSwapReconnects(t *testing.T) {
	ps := newPadSet(0, 0)
	ps.poll([]padSnapshot{std(nil, 0, 0, 0, 0)})
	b := std(nil, 0, 0, 0, 0)
	b.ID = "Other"
	evs := ps.poll([]padSnapshot{b})
	if len(evs) != 2 || evs[0] != (event.GamepadDisconnected{}) || evs[1] != (event.GamepadConnected{Name: "Other"}) {
		t.Fatalf("a new device in the same slot: %#v", evs)
	}
}

func TestPadDeadZone(t *testing.T) {
	ps := newPadSet(0.3, 0)
	ps.poll([]padSnapshot{std(nil, 0, 0, 0, 0)})
	if evs := ps.poll([]padSnapshot{std(nil, 0.2, 0, 0, 0)}); len(evs) != 0 {
		t.Errorf("inside the dead zone: %#v", evs)
	}
	evs := ps.poll([]padSnapshot{std(nil, 0.6, 0, 0, 0)})
	if len(evs) != 1 {
		t.Fatalf("outside: %#v", evs)
	}
	if a := evs[0].(event.GamepadAxis); a.Axis != gamepad.LeftX || a.Value <= 0 || a.Value > 0.6 {
		t.Errorf("axis = %#v", a)
	}
}

// A page can hand back anything; slots and arrays beyond the limits are ignored.
func TestPadLimits(t *testing.T) {
	ps := newPadSet(0, 0)
	big := padSnapshot{Index: maxPads, Connected: true, ID: "x"}
	neg := padSnapshot{Index: -1, Connected: true, ID: "x"}
	huge := padSnapshot{Index: 1, Connected: true, ID: "x", Buttons: make([]padButton, 100000), Axes: make([]float64, 100000)}
	huge.Axes[0] = math.NaN()
	evs := ps.poll([]padSnapshot{big, neg, huge})
	if len(evs) != 1 {
		t.Fatalf("only the pad in range connects: %#v", evs)
	}
}

func TestPointerButtonAndModifiers(t *testing.T) {
	for b, want := range map[int]event.Button{0: event.ButtonLeft, 1: event.ButtonMiddle, 2: event.ButtonRight, 3: event.ButtonBack, 4: event.ButtonForward} {
		if got, ok := pointerButton(b); !ok || got != want {
			t.Errorf("button %d = %v %v", b, got, ok)
		}
	}
	if _, ok := pointerButton(7); ok {
		t.Error("button 7 must be refused")
	}
	if m := modifiers(true, false, false, true, false, true); m != keys.Shift|keys.Meta|keys.NumLock {
		t.Errorf("modifiers = %v", m)
	}
}

func TestDamageRects(t *testing.T) {
	f := backend.Frame{Width: 100, Height: 50}
	if r := damageRects(f, 80, 80); len(r) != 1 || r[0] != (rect{0, 0, 80, 50}) {
		t.Errorf("whole frame clipped to the canvas: %v", r)
	}
	f.Damage = []placement.Rect{{X: -5, Y: 10, Width: 20, Height: 100}, {X: 200, Y: 0, Width: 5, Height: 5}, {X: 90, Y: 0, Width: 30, Height: 4}}
	r := damageRects(f, 100, 100)
	if len(r) != 2 || r[0] != (rect{0, 10, 15, 40}) || r[1] != (rect{90, 0, 10, 4}) {
		t.Errorf("damage rects = %v", r)
	}
}

func TestRGBAFromBGRA(t *testing.T) {
	// One opaque, one half-transparent premultiplied, one clear pixel.
	px := []byte{
		0x10, 0x20, 0x30, 0xff,
		0x40, 0x20, 0x10, 0x80,
		0x05, 0x06, 0x07, 0x00,
	}
	got := rgbaFromBGRA(nil, backend.Frame{Pix: px, Width: 3, Height: 1}, rect{0, 0, 3, 1})
	want := []byte{0x30, 0x20, 0x10, 0xff, 0x20, 0x40, 0x80, 0x80, 0, 0, 0, 0}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("pixel bytes = %v, want %v", got, want)
		}
	}
	// A sub-rectangle honours the stride.
	f := backend.Frame{Pix: make([]byte, 16*2), Width: 4, Height: 2, Stride: 16}
	f.Pix[16+4+3] = 255 // alpha of pixel (1,1)
	sub := rgbaFromBGRA(nil, f, rect{1, 1, 1, 1})
	if len(sub) != 4 || sub[3] != 255 {
		t.Errorf("sub-rect = %v", sub)
	}
}

func FuzzPadPoll(f *testing.F) {
	f.Add([]byte{1, 2, 3, 4}, 0.5, "standard")
	f.Fuzz(func(t *testing.T, raw []byte, v float64, mapping string) {
		s := padSnapshot{Index: int(raw0(raw)) % 20, Connected: len(raw)%3 != 0, ID: string(raw), Mapping: mapping}
		for _, b := range raw {
			s.Buttons = append(s.Buttons, padButton{Pressed: b&1 == 1, Value: v * float64(b) / 255})
			s.Axes = append(s.Axes, v*float64(b)-1)
		}
		ps := newPadSet(0, 0)
		for i := 0; i < 3; i++ {
			for _, e := range ps.poll([]padSnapshot{s}) {
				if a, ok := e.(event.GamepadAxis); ok && (math.IsNaN(float64(a.Value)) || a.Value < -1 || a.Value > 1) {
					t.Fatalf("axis out of range: %v", a)
				}
			}
			s.Connected = !s.Connected
		}
	})
}

func raw0(b []byte) byte {
	if len(b) == 0 {
		return 0
	}
	return b[0]
}

func FuzzClipText(f *testing.F) {
	f.Add("a😀é", 3)
	f.Fuzz(func(t *testing.T, s string, n int) {
		if n < 0 {
			n = -n
		}
		got := clipText(s, n%64)
		if len(got) > n%64 || (utf8.ValidString(s) && !utf8.ValidString(got)) {
			t.Fatalf("clipText(%q, %d) = %q", s, n%64, got)
		}
	})
}

func FuzzRGBA(f *testing.F) {
	f.Add([]byte{1, 2, 3, 4, 5, 6, 7, 8}, 2, 1, 0, 0, 2, 1)
	f.Fuzz(func(t *testing.T, px []byte, w, h, x, y, rw, rh int) {
		if w <= 0 || h <= 0 || w > 64 || h > 64 || len(px) < w*h*4 {
			return
		}
		fr := backend.Frame{Pix: px, Width: w, Height: h, Damage: []placement.Rect{{X: x, Y: y, Width: rw, Height: rh}}}
		for _, r := range damageRects(fr, w, h) {
			if got := rgbaFromBGRA(nil, fr, r); len(got) != r.w*r.h*4 {
				t.Fatalf("length %d for %v", len(got), r)
			}
		}
	})
}

func BenchmarkPadPoll(b *testing.B) {
	ps := newPadSet(0, 0)
	a, c := std(map[int]float64{0: 1}, 0.2, 0, 0, 0), std(nil, 0.4, 0, 0, 0)
	ps.poll([]padSnapshot{a})
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		if i&1 == 0 {
			ps.poll([]padSnapshot{c})
		} else {
			ps.poll([]padSnapshot{a})
		}
	}
}

func BenchmarkWheelNotches(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		wheelNotches(0, 100, 0)
	}
}

func BenchmarkRGBAFromBGRA800x600(b *testing.B) {
	f := backend.Frame{Pix: make([]byte, 800*600*4), Width: 800, Height: 600}
	for i := 3; i < len(f.Pix); i += 4 {
		f.Pix[i] = 255
	}
	var dst []byte
	b.ReportAllocs()
	b.SetBytes(int64(len(f.Pix)))
	for b.Loop() {
		dst = rgbaFromBGRA(dst, f, rect{0, 0, 800, 600})
	}
}

// Text dragged from another page must not pass for files on this machine.
func TestWithoutFiles(t *testing.T) {
	in := "https://example.com/a\r\nfile:///etc/passwd\r\n FILE:/x\r\n"
	if got := withoutFiles(in); got != "https://example.com/a\r\n" {
		t.Errorf("%q", got)
	}
}

func TestAllowedActions(t *testing.T) {
	for s, want := range map[string]event.DragAction{"none": event.DragNone, "copyMove": event.DragCopy | event.DragMove,
		"uninitialized": event.DragCopy | event.DragMove | event.DragLink} {
		if got := allowedActions(s); got != want {
			t.Errorf("%q: %v", s, got)
		}
	}
}
