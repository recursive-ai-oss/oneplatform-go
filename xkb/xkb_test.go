package xkb

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"recursiveai.org/go/oneplatform/keys"
)

func load(t testing.TB, name string) *Keymap {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	km, err := ParseBytes(b)
	if err != nil {
		t.Fatal(err)
	}
	return km
}

// Keycodes of testdata/mini.xkb.
const (
	kQ, k1, kLShift, kRShift, kCtrl, kCaps, kNum, kKP7, kAltGr, kE = 24, 10, 50, 62, 37, 66, 77, 79, 108, 26
)

func TestKeysAndText(t *testing.T) {
	km := load(t, "mini.xkb")
	s := km.NewState()
	if s.Text(kQ) != "q" || s.Text(k1) != "1" || s.Text(kKP7) != "" {
		t.Fatal("base level")
	}
	s.UpdateKey(kLShift, true)
	if s.Text(kQ) != "Q" || s.Text(k1) != "!" || s.Modifiers() != keys.Shift {
		t.Fatal("shift level")
	}
	s.UpdateKey(kLShift, false)
	s.UpdateKey(kCaps, true)
	s.UpdateKey(kCaps, false)
	if s.Text(kQ) != "Q" || s.Text(k1) != "1" || s.Modifiers() != keys.CapsLock {
		t.Fatal("caps lock latches")
	}
	s.UpdateKey(kLShift, true)
	if s.Text(kQ) != "q" {
		t.Fatal("caps lock with shift cancels")
	}
	s.UpdateKey(kLShift, false)
	s.UpdateKey(kCaps, true)
	s.UpdateKey(kCaps, false)
	if s.Modifiers() != 0 {
		t.Fatal("second caps press unlocks")
	}
}

func TestVirtualModifierLevel(t *testing.T) {
	km := load(t, "mini.xkb")
	s := km.NewState()
	s.UpdateKey(kAltGr, true)
	if s.Text(kE) != "€" {
		t.Fatalf("AltGr: %q", s.Text(kE))
	}
	s.UpdateKey(kLShift, true)
	if s.Text(kE) != "¢" {
		t.Fatalf("Shift+AltGr: %q", s.Text(kE))
	}
	s.UpdateKey(kAltGr, false)
	s.UpdateKey(kLShift, false)
	if s.Text(kE) != "e" {
		t.Fatal("released")
	}
}

func TestSecondLayoutAndWrap(t *testing.T) {
	km := load(t, "mini2.xkb")
	if km.NumLayouts() != 2 || km.LayoutName(0) != "Mini" || km.LayoutName(1) != "Greek" || km.LayoutName(2) != "" {
		t.Fatalf("layouts %d %q", km.NumLayouts(), km.LayoutName(1))
	}
	s := km.NewState()
	s.UpdateMask(Mask{Group: 1})
	if s.Layout() != 1 || s.Text(kQ) != "χ" {
		t.Fatalf("layout 1: %d %q", s.Layout(), s.Text(kQ))
	}
	if s.Text(25) != "w" { // a key with one layout wraps to it
		t.Fatal("single-layout key under layout 1")
	}
	s.UpdateMask(Mask{Group: 5}) // beyond the keymap wraps
	if s.Layout() != 1 {
		t.Fatal("group wraps")
	}
}

func TestMaskRoundTripAndKeyThenMask(t *testing.T) {
	km := load(t, "mini.xkb")
	s := km.NewState()
	s.UpdateKey(kLShift, true)
	m := s.Mask()
	if m.Depressed != ModShift {
		t.Fatalf("mask %+v", m)
	}
	s.UpdateMask(Mask{})
	s.UpdateKey(kLShift, false) // stale release must not underflow
	s.UpdateMask(Mask{Locked: ModLock | Mod2, Depressed: 0xffffff00})
	if s.Modifiers() != keys.CapsLock|keys.NumLock {
		t.Fatalf("bits above the real modifiers are ignored: %v", s.Modifiers())
	}
}

func TestKeyMetadata(t *testing.T) {
	km := load(t, "mini.xkb")
	if km.MinKeycode() != 8 || km.MaxKeycode() != 255 || !km.HasKey(kQ) || km.HasKey(1) {
		t.Fatal("range")
	}
	if km.KeyName(kQ) != "AD01" {
		t.Fatal(km.KeyName(kQ))
	}
	if c, ok := km.KeycodeByName("AD01"); !ok || c != kQ {
		t.Fatal("by name")
	}
	if got := km.KeysymsAt(kE, 0, 2); len(got) != 1 || got[0].String() != "EuroSign" {
		t.Fatalf("keysyms %v", got)
	}
	if km.KeysymsAt(kE, 3, 0) != nil || km.NumLevels(kE, 0) != 4 || km.NumLevels(999, 0) != 0 {
		t.Fatal("bounds")
	}
	n := 0
	for range km.Keycodes() {
		n++
	}
	if n != 28 {
		t.Fatalf("%d keycodes", n)
	}
	if KeyFor(kQ) != keys.KeyQ || KeyFor(3) != keys.KeyUnknown || KeyFor(1<<20) != keys.KeyUnknown {
		t.Fatal("KeyFor")
	}
}

func TestKeysym(t *testing.T) {
	for _, c := range []struct {
		name string
		sym  Keysym
		r    rune
	}{{"a", 'a', 'a'}, {"eacute", 0xe9, 0xe9}, {"Greek_ALPHA", 0x7c1, 0x391}, {"U03C7", 0x10003c7, 0x3c7}, {"KP_7", 0xffb7, '7'}, {"Return", 0xff0d, '\r'}, {"0x41", 0x41, 'A'}} {
		s, ok := ParseKeysym(c.name)
		if !ok || s != c.sym {
			t.Errorf("ParseKeysym(%q) = %#x, %v", c.name, s, ok)
		}
		if r, ok := s.Rune(); !ok || r != c.r {
			t.Errorf("%q rune = %U, %v", c.name, r, ok)
		}
	}
	if _, ok := ParseKeysym("Shift_L"); !ok {
		t.Error("Shift_L")
	}
	if r, ok := Keysym(0xffe1).Rune(); ok {
		t.Errorf("Shift_L has a rune %U", r)
	}
	for _, bad := range []string{"", "NoSuchKeysym", "U+zz", "0x", "0xffffffffff", "U110000"} {
		if _, ok := ParseKeysym(bad); ok {
			t.Errorf("accepted %q", bad)
		}
	}
	if Keysym(0xffe1).String() != "Shift_L" || Keysym(0x1ffffff0).String() != "0x1ffffff0" {
		t.Error("String")
	}
}

func TestLatchAndLockGroup(t *testing.T) {
	const src = `xkb_keymap {
 xkb_keycodes { minimum=8; maximum=20; <A>=9; <SH>=10; <GR>=11; <LA>=12; };
 xkb_types { type "ONE_LEVEL" { modifiers=none; map[none]=Level1; }; type "TWO_LEVEL" { modifiers=Shift; map[Shift]=Level2; }; };
 xkb_compat {
  interpret Shift_L { action = SetMods(modifiers=Shift); };
  interpret ISO_Next_Group { action = LockGroup(group=+1); };
  interpret ISO_Group_Latch { action = LatchGroup(group=2); };
 };
 xkb_symbols {
  key <A> { type="TWO_LEVEL", [a, A], [b, B] };
  key <SH> { [Shift_L] };
  key <GR> { [ISO_Next_Group] };
  key <LA> { [ISO_Group_Latch] };
 };
};`
	km, err := Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	s := km.NewState()
	s.UpdateKey(11, true)
	s.UpdateKey(11, false)
	if s.Layout() != 1 || s.Text(9) != "b" {
		t.Fatalf("lock group: %d", s.Layout())
	}
	s.UpdateKey(11, true)
	s.UpdateKey(11, false)
	if s.Layout() != 0 {
		t.Fatal("wraps back")
	}
	s.UpdateKey(12, true)
	s.UpdateKey(12, false)
	if s.Layout() != 1 {
		t.Fatal("latched group")
	}
	s.UpdateKey(9, true) // another key press spends the latch
	if s.Layout() != 0 {
		t.Fatal("latch spent by the next key")
	}
	if !s.UpdateKey(10, true) || s.UpdateKey(10, true) || !s.UpdateKey(10, false) || s.UpdateKey(10, false) {
		t.Fatal("UpdateKey change report")
	}
}

func TestMalformed(t *testing.T) {
	cases := map[string]string{
		"empty":     "",
		"words":     "hello world",
		"open":      "xkb_keymap {",
		"nosyms":    "xkb_keymap { xkb_keycodes { <A>=9; }; };",
		"include":   "xkb_keymap { xkb_keycodes { include \"x\" }; };",
		"badnumber": "xkb_keymap { xkb_keycodes { <A>=99999999999999; }; xkb_symbols { }; };",
		"unknowntype": `xkb_keymap { xkb_keycodes { <A>=9; }; xkb_types { }; xkb_compat { };
		  xkb_symbols { key <A> { type="NOPE", [ a ] }; }; };`,
		"unterminated": `xkb_keymap { xkb_keycodes { <A>=9; }; xkb_symbols { name[Group1] = "abc`,
		"comment":      "xkb_keymap { /* never closed",
		"trailing":     "xkb_keymap { xkb_keycodes { }; xkb_symbols { }; }; junk",
		"badbyte":      "xkb_keymap { \x01 }",
		"twice":        "xkb_keymap { xkb_keycodes { }; xkb_keycodes { }; };",
		"minmax":       "xkb_keymap { xkb_keycodes { minimum=20; maximum=10; }; xkb_symbols { }; };",
	}
	for name, src := range cases {
		_, err := Parse(src)
		var pe *ParseError
		if !errors.Is(err, ErrMalformed) || !errors.As(err, &pe) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	_, err := Parse("xkb_keymap {\n  xkb_keycodes {\n    <A> = ;\n")
	var pe *ParseError
	if !errors.As(err, &pe) || pe.Line != 3 || !strings.Contains(err.Error(), "3:") {
		t.Errorf("position: %v", err)
	}
}

func TestLimits(t *testing.T) {
	if _, err := Parse(strings.Repeat("{", 5000)); !errors.Is(err, ErrMalformed) {
		t.Error("deep braces")
	}
	deep := "xkb_keymap { xkb_keycodes { }; xkb_symbols { key <A> { actions[Group1] = [ SetMods(modifiers=" + strings.Repeat("(", 5000)
	if _, err := Parse(deep); !errors.Is(err, ErrMalformed) {
		t.Error("deep parentheses")
	}
	if _, err := Parse(strings.Repeat(" ", maxInput+1)); !errors.Is(err, ErrMalformed) {
		t.Error("oversize text")
	}
	if _, err := ParseBytes([]byte(strings.Repeat(" ", maxInput+2))); !errors.Is(err, ErrMalformed) {
		t.Error("oversize bytes")
	}
	// A huge declared keycode range must not allocate by that number.
	if _, err := Parse("xkb_keymap { xkb_keycodes { maximum = 4000000000; }; xkb_symbols { }; };"); !errors.Is(err, ErrMalformed) {
		t.Error("huge maximum")
	}
	var b strings.Builder
	b.WriteString("xkb_keymap { xkb_keycodes { }; xkb_types { type \"T\" { modifiers=Shift;")
	for i := 0; i < maxEntries+1; i++ {
		b.WriteString("map[Shift]=Level2;")
	}
	b.WriteString("}; }; xkb_symbols { }; };")
	if _, err := Parse(b.String()); !errors.Is(err, ErrMalformed) {
		t.Error("too many entries")
	}
	// Long strings are cut off.
	if _, err := Parse("xkb_keymap \"" + strings.Repeat("a", maxString+1) + "\" {}"); !errors.Is(err, ErrMalformed) {
		t.Error("long string")
	}
}

func TestTrailingNUL(t *testing.T) {
	b, _ := os.ReadFile("testdata/mini.xkb")
	if _, err := ParseBytes(append(b, 0)); err != nil {
		t.Fatal(err)
	}
}

func FuzzParse(f *testing.F) {
	for _, n := range []string{"mini.xkb", "mini2.xkb"} {
		b, _ := os.ReadFile("testdata/" + n)
		f.Add(string(b))
	}
	f.Add("xkb_keymap { xkb_keycodes { <A>=9; }; xkb_symbols { key <A> { [a] }; }; };")
	f.Add("xkb_keymap {{{{")
	f.Fuzz(func(t *testing.T, src string) {
		km, err := Parse(src)
		if err != nil {
			if !errors.Is(err, ErrMalformed) {
				t.Fatalf("error does not match ErrMalformed: %v", err)
			}
			return
		}
		s := km.NewState()
		for c := range km.Keycodes() {
			s.UpdateKey(c, true)
			s.Text(c)
			s.Keysyms(c)
			s.UpdateKey(c, false)
		}
		s.UpdateMask(Mask{Depressed: 0xff, Group: 7})
		for c := uint32(0); c < 300; c++ {
			s.Text(c)
		}
	})
}

func FuzzParseKeysym(f *testing.F) {
	for _, s := range []string{"a", "Shift_L", "U03C7", "0x1008ff11", "", "U+"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if k, ok := ParseKeysym(s); ok {
			k.Rune()
			_ = k.String()
		}
	})
}

func ExampleParse() {
	km, err := Parse(`xkb_keymap {
  xkb_keycodes { minimum = 8; maximum = 255; <AD01> = 24; <LFSH> = 50; };
  xkb_types { type "ALPHABETIC" { modifiers = Shift + Lock; map[Shift] = Level2; map[Lock] = Level2; }; };
  xkb_compat { interpret Shift_L { action = SetMods(modifiers = Shift); }; };
  xkb_symbols { key <AD01> { [ q, Q ] }; key <LFSH> { [ Shift_L ] }; modifier_map Shift { <LFSH> }; };
};`)
	if err != nil {
		fmt.Println(err)
		return
	}
	st := km.NewState()
	fmt.Printf("%s %v\n", st.Text(24), xkbKey(24))
	st.UpdateKey(50, true)
	fmt.Printf("%s %v\n", st.Text(24), st.Modifiers())
	// Output:
	// q Q
	// Q shift
}

func xkbKey(code uint32) keys.Key { return KeyFor(code) }

func ExampleParse_malformed() {
	_, err := Parse("not a keymap")
	fmt.Println(errors.Is(err, ErrMalformed), err)
	// Output: true xkb: 1:1: expected xkb_keymap, found "not"
}

func BenchmarkParse(b *testing.B) {
	src, _ := os.ReadFile("testdata/mini.xkb")
	text := string(src)
	b.SetBytes(int64(len(text)))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Parse(text); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkText(b *testing.B) {
	km := load(b, "mini.xkb")
	s := km.NewState()
	s.UpdateKey(kLShift, true)
	b.ReportAllocs()
	for b.Loop() {
		if s.Text(kQ) != "Q" {
			b.Fatal("text")
		}
	}
}

func BenchmarkUpdateKey(b *testing.B) {
	km := load(b, "mini.xkb")
	s := km.NewState()
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		s.UpdateKey(kLShift, i&1 == 0)
	}
}

// The shape of the keymap KWin sends: XF86 keysyms under their full names, in
// symbols and in an interpretation, beside names this table does not have.
func TestCompositorKeymapNames(t *testing.T) {
	const src = `xkb_keymap {
 xkb_keycodes { minimum=8; maximum=255; <ESC>=9; <FK01>=67; <MENU>=135; <NEW>=200; };
 xkb_types { type "ONE_LEVEL" { modifiers=none; map[none]=Level1; }; type "TWO_LEVEL" { modifiers=Shift; map[Shift]=Level2; }; };
 xkb_compat {
  interpret XF86Switch_VT_1+AnyOfOrNone(all) { action= SwitchScreen(screen=1,!same); };
  interpret XF86NotYetDefined+AnyOfOrNone(all) { action= NoAction(); };
 };
 xkb_symbols {
  key <ESC> { [ Escape ] };
  key <FK01> { [ F1, XF86Switch_VT_1 ] };
  key <MENU> { [ Menu ] };
  key <NEW> { [ XF86NotYetDefined, a ] };
 };
};`
	km, err := Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	st := km.NewState()
	for code, want := range map[uint32]Keysym{9: 0xff1b, 67: 0xffbe, 135: 0xff67, 200: NoSymbol} {
		var got Keysym
		if syms := st.Keysyms(code); len(syms) > 0 {
			got = syms[0]
		}
		if got != want {
			t.Errorf("key %d = %v, want %v", code, got, want)
		}
	}
	st.UpdateMask(Mask{Depressed: 1})
	for code, want := range map[uint32]Keysym{67: 0x1008fe01, 200: 'a'} {
		if syms := st.Keysyms(code); len(syms) != 1 || syms[0] != want {
			t.Errorf("shifted key %d = %v, want %v", code, syms, want)
		}
	}
	for name, want := range map[string]Keysym{
		"XF86Switch_VT_1": 0x1008fe01, "XF86AudioMute": 0x1008ff12, "XF86MediaPlayPause": 0x100810a4,
	} {
		if got, ok := ParseKeysym(name); !ok || got != want || got.String() != name {
			t.Errorf("ParseKeysym(%q) = %#x (%v), %v", name, got, got, ok)
		}
	}
}
