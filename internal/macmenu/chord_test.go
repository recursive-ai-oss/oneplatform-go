package macmenu

import (
	"testing"

	"recursiveai.org/go/oneplatform/keys"
)

func TestParseChord(t *testing.T) {
	for _, c := range []struct {
		text string
		menu bool
		want Chord
	}{
		{"Ctrl+R", true, Chord{Command, "r", keys.KeyR}},
		{"CTRL+ALT+k", false, Chord{Control | Option, "k", keys.KeyK}},
		{"MacCtrl+Shift+F5", true, Chord{Control | Shift, "\uf708", keys.KeyF5}},
		{"LOGO+space", false, Chord{Command, " ", keys.KeySpace}},
		{"Cmd++", true, Chord{Command, "+", keys.KeyEqual}},
		{"7", true, Chord{0, "7", keys.KeyDigit7}},
	} {
		got, err := ParseChord(c.text, c.menu)
		if err != nil || got != c.want {
			t.Errorf("ParseChord(%q) = %+v, %v; want %+v", c.text, got, err, c.want)
		}
	}
	for _, bad := range []string{"", "Ctrl+", "CTRL+ALT+Nonsense", "Hyper+a", "f0", "f25", "f1x", "\xff"} {
		if got, err := ParseChord(bad, true); err == nil {
			t.Errorf("ParseChord(%q) = %+v, want an error", bad, got)
		}
	}
	if got := (Command | Shift).Carbon(); got != 0x300 {
		t.Errorf("Carbon = %#x", got)
	}
	if got := Mnemonic("&File && more"); got != "File & more" {
		t.Errorf("Mnemonic = %q", got)
	}
}

func FuzzParseChord(f *testing.F) {
	f.Add("Ctrl+Shift+S", true)
	f.Add("CTRL+ALT+F12", false)
	f.Fuzz(func(t *testing.T, s string, menu bool) {
		if c, err := ParseChord(s, menu); err == nil && c.Equivalent == "" {
			t.Fatalf("%q parsed without a key", s)
		}
	})
}

func BenchmarkParseChord(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		if _, err := ParseChord("Ctrl+Shift+F5", true); err != nil {
			b.Fatal(err)
		}
	}
}

func TestFormatReadsBack(t *testing.T) {
	for _, want := range []string{"Ctrl+N", "Ctrl+Shift+S", "MacCtrl+Ctrl+F", "Ctrl+Alt+F5", "Alt+Left", "Ctrl+,"} {
		c, err := ParseChord(want, true)
		if err != nil {
			t.Fatal(err)
		}
		if got := Format(c.Equivalent, c.Mods.Cocoa()); got != want {
			t.Errorf("Format of %q = %q", want, got)
		}
	}
	if got := Format("", 1<<20); got != "" {
		t.Errorf("no equivalent = %q", got)
	}
}
