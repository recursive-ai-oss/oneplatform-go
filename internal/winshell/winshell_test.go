//go:build windows

package winshell

import (
	"testing"

	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

func TestParseChord(t *testing.T) {
	cases := []struct {
		in   string
		mods uint32
		vk   uint16
		desc string
	}{
		{"CTRL+ALT+d", w32.MOD_CONTROL | w32.MOD_ALT, 'D', "Ctrl+Alt+D"},
		{"ctrl+shift+F5", w32.MOD_CONTROL | w32.MOD_SHIFT, 0x74, "Ctrl+Shift+F5"},
		{"F9", 0, 0x78, "F9"},
		{"LOGO+Return", w32.MOD_WIN, 0x0D, "Win+Return"},
		{"CTRL+ALT+,", w32.MOD_CONTROL | w32.MOD_ALT, 0xBC, "Ctrl+Alt+,"},
		{"CTRL+ALT+space", w32.MOD_CONTROL | w32.MOD_ALT, 0x20, "Ctrl+Alt+Space"},
		{"SHIFT+F24", w32.MOD_SHIFT, 0x87, "Shift+F24"},
		{"ALT+Left", w32.MOD_ALT, 0x25, "Alt+Left"},
		{"CTRL+ALT+SHIFT+LOGO+9", w32.MOD_CONTROL | w32.MOD_ALT | w32.MOD_SHIFT | w32.MOD_WIN, '9', "Ctrl+Alt+Shift+Win+9"},
	}
	for _, c := range cases {
		got, desc, err := ParseChord(c.in)
		if err != nil || got.Mods != c.mods || got.VK != c.vk || desc != c.desc {
			t.Errorf("ParseChord(%q) = %+v %q %v, want mods %#x vk %#x %q", c.in, got, desc, err, c.mods, c.vk, c.desc)
		}
	}
	for _, bad := range []string{"", "CTRL+", "CTRL+ALT+nokey", "HYPER+a", "F25", "a+b"} {
		if _, _, err := ParseChord(bad); err == nil {
			t.Errorf("ParseChord(%q) accepted a chord it cannot bind", bad)
		}
	}
}

func FuzzParseChord(f *testing.F) {
	for _, s := range []string{"CTRL+ALT+d", "F9", "+", "CTRL++", "\x00", "a+b+c+d+e+f"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if c, desc, err := ParseChord(s); err == nil && (c.VK == 0 || desc == "") {
			t.Fatalf("ParseChord(%q) accepted with no key: %+v %q", s, c, desc)
		}
	})
}

func TestDefaultExt(t *testing.T) {
	for in, want := range map[string]string{"*.txt": "txt", "*.tar.gz": "", "*.*": "", "report*": "", "*.md": "md"} {
		if got := defaultExt(Filter{Globs: []string{in}}); got != want {
			t.Errorf("defaultExt(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPlain(t *testing.T) {
	for in, want := range map[string]string{"&Save": "Save", "Fish && Chips": "Fish & Chips", "A&&": "A&", "&": ""} {
		if got := plain(in); got != want {
			t.Errorf("plain(%q) = %q, want %q", in, got, want)
		}
	}
}

func BenchmarkParseChord(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		if _, _, err := ParseChord("CTRL+ALT+SHIFT+F9"); err != nil {
			b.Fatal(err)
		}
	}
}
