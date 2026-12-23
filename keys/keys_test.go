package keys

import (
	"errors"
	"fmt"
	"testing"
)

func TestTablesRoundTrip(t *testing.T) {
	n := 0
	for k := range All() {
		n++
		if got, ok := ParseKey(k.String()); !ok || got != k {
			t.Errorf("ParseKey(%q) = %v, %v", k.String(), got, ok)
		}
		// KanjiMode has no KeyboardEvent.code value.
		if k != KeyKanjiMode && (k.DOMCode() == "" || FromDOMCode(k.DOMCode()) != k) {
			t.Errorf("DOM code of %v does not round-trip: %q", k, k.DOMCode())
		}
		if c := k.Evdev(); c >= 0 && FromEvdev(c) != k {
			t.Errorf("evdev of %v does not round-trip: %d", k, c)
		}
		if c := k.MacVK(); c >= 0 && FromMacVK(c) != k {
			t.Errorf("mac vk of %v does not round-trip: %d", k, c)
		}
		if c, ext, ok := k.WindowsScan(); ok && FromWindowsScan(c, ext) != k {
			t.Errorf("scan of %v does not round-trip: %d %v", k, c, ext)
		}
	}
	if n != 125 {
		t.Errorf("%d keys, want 125", n)
	}
}

func TestUnknownCodes(t *testing.T) {
	for _, c := range []int{-1, 255, 99999, 1 << 40} {
		if FromEvdev(c) != KeyUnknown || FromMacVK(c) != KeyUnknown || FromHIDUsage(c) != KeyUnknown ||
			FromAndroid(c) != KeyUnknown || FromWindowsVK(c) != KeyUnknown || FromWindowsScan(c, true) != KeyUnknown {
			t.Errorf("code %d maps to a key", c)
		}
	}
	if KeyUnknown.Evdev() != -1 || KeyUnknown.MacVK() != -1 || Key(250).String() != "Unknown" || Key(250).Valid() {
		t.Error("unknown key conversions")
	}
	if _, ok := ParseKey("NoSuchKey"); ok {
		t.Error("ParseKey accepted a bad name")
	}
}

func TestModifiers(t *testing.T) {
	m := Shift | Alt | NumLock
	if got := m.String(); got != "shift+alt+num_lock" {
		t.Errorf("String = %q", got)
	}
	if !m.Has(Shift|Alt) || m.Has(Control) {
		t.Error("Has")
	}
	if Modifiers(0).String() != "none" || Modifiers(0).Names() == nil {
		t.Error("empty set")
	}
	if v, ok := ParseModifier("caps_lock"); !ok || v != CapsLock {
		t.Error("ParseModifier")
	}
	if ModifiersFromMac(0x00a0_0000|0x20000|2) != Shift {
		t.Error("mac flags: device and numeric-pad bits must be ignored")
	}
	if ModifiersFromAndroid(0x11003) != Shift|Control|Alt|Meta {
		t.Error("android meta")
	}
}

func TestMacTypedText(t *testing.T) {
	cases := []struct {
		in   string
		mods Modifiers
		want string
		ok   bool
	}{
		{"a", 0, "a", true}, {"å", Alt, "å", true}, {"a", Control, "", false}, {"c", Meta, "", false},
		{"\r", 0, "", false}, {"\uf700", 0, "", false}, {"\uf900", 0, "\uf900", true}, {"", 0, "", false},
		{"\xff", 0, "", false}, {"\u007f", 0, "", false}, {"\u0085", 0, "", false},
	}
	for _, c := range cases {
		got, ok := MacTypedText(c.in, c.mods)
		if got != c.want || ok != c.ok {
			t.Errorf("MacTypedText(%q, %v) = %q, %v", c.in, c.mods, got, ok)
		}
	}
}

func TestState(t *testing.T) {
	var s State
	if e := s.Key(KeyLeftShift, true); e.Modifiers != Shift || e.Repeat {
		t.Errorf("shift down: %+v", e)
	}
	s.Key(KeyRightShift, true)
	s.Key(KeyLeftShift, false)
	if s.Modifiers() != Shift || !s.Down(KeyRightShift) || s.Down(KeyLeftShift) {
		t.Error("one Shift still held")
	}
	d, u := s.Press(KeyA)
	if d.Kind != KeyDown || u.Kind != KeyUp || d.Modifiers != Shift {
		t.Errorf("press: %+v %+v", d, u)
	}
	s.Key(KeyB, true)
	if e := s.Key(KeyB, true); !e.Repeat {
		t.Error("second down is a repeat")
	}
	if e := s.Key(KeyZ, false); e.Kind != KeyUp {
		t.Error("release of a key not held still reports")
	}
	if e := s.Key(Key(200), true); e.Key != KeyUnknown {
		t.Error("out-of-range key is Unknown")
	}
}

func TestText(t *testing.T) {
	if _, err := Text(""); !errors.Is(err, ErrEmptyText) {
		t.Error("empty text")
	}
	if _, err := Text("\xff"); !errors.Is(err, ErrInvalidUTF8) {
		t.Error("invalid text")
	}
	e, err := Composition("\U0001F600a", WithCursor(2, 3))
	if err != nil || e.CursorStart != 2 || e.CursorEnd != 3 {
		t.Errorf("astral cursor: %+v %v", e, err)
	}
	if e, _ := Composition("ab"); e.CursorStart != 2 || e.CursorEnd != 2 {
		t.Errorf("default cursor at end: %+v", e)
	}
	if e, _ := Composition("ab", WithCursor(-1, -1)); e.CursorStart != -1 {
		t.Error("no cursor")
	}
	for _, sp := range [][2]int{{-2, 0}, {0, 3}, {2, 1}, {-1, 0}} {
		if _, err := Composition("ab", WithCursor(sp[0], sp[1])); !errors.Is(err, ErrCursorRange) {
			t.Errorf("span %v accepted", sp)
		}
	}
	if e, err := Composition(""); err != nil || e.CursorEnd != 0 {
		t.Error("empty composition ends it")
	}
}

func TestHIDAndroid(t *testing.T) {
	if !HIDPrintable(0x04) || HIDPrintable(0x28) || HIDPrintable(0x2b) || HIDPrintable(0xe0) || !HIDPrintable(0x62) {
		t.Error("HIDPrintable")
	}
	if n, ok := AndroidPadButton(96); !ok || n != "South" {
		t.Error("pad south")
	}
	if _, ok := AndroidPadButton(29); ok || !AndroidDigitalTrigger(104) || AndroidDigitalTrigger(96) {
		t.Error("pad or trigger")
	}
}

func FuzzTextAndComposition(f *testing.F) {
	for _, s := range []string{"", "a", "\U0001F600", "e\u0301", "\xff\xfe", "\x00"} {
		f.Add(s, 0, 1)
	}
	f.Fuzz(func(t *testing.T, s string, a, b int) {
		Text(s)
		if e, err := Composition(s, WithCursor(a, b)); err == nil {
			if e.CursorStart > UTF16Len(s) || e.CursorEnd > UTF16Len(s) {
				t.Fatalf("cursor beyond text: %+v", e)
			}
		}
		MacTypedText(s, Modifiers(a))
	})
}

func ExampleFromEvdev() {
	fmt.Println(FromEvdev(30), FromEvdev(42), FromEvdev(9999))
	// Output: A LeftShift Unknown
}

func ExampleState() {
	var s State
	s.Key(KeyLeftControl, true)
	d, u := s.Press(KeyC)
	fmt.Println(d.Kind, d.Key, d.Modifiers, u.Kind)
	// Output: key_down C control key_up
}

func ExampleComposition() {
	e, _ := Composition("nihao", WithCursor(1, 3))
	fmt.Println(e.Kind, e.Text, e.CursorStart, e.CursorEnd)
	// Output: text_composition nihao 1 3
}

func BenchmarkFromEvdev(b *testing.B) {
	b.ReportAllocs()
	var k Key
	for i := 0; b.Loop(); i++ {
		k = FromEvdev(i & 127)
	}
	_ = k
}

func BenchmarkStateKey(b *testing.B) {
	b.ReportAllocs()
	var s State
	for i := 0; b.Loop(); i++ {
		s.Key(KeyA, i&1 == 0)
	}
}
