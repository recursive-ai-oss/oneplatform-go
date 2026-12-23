package dragdrop

import (
	"slices"
	"strings"
	"testing"
)

func TestWindowsFormats(t *testing.T) {
	paths := []string{`C:\a b.txt`, `C:\日本`}
	if got := ParseDropFiles(DropFiles(paths)); !slices.Equal(got, paths) {
		t.Fatalf("%q", got)
	}
	if s := UTF16String(UTF16Bytes("héllo")); s != "héllo" {
		t.Fatal(s)
	}
	if f, ok := ParseCFHTML(CFHTML([]byte("<b>x</b>"))); !ok || string(f) != "<b>x</b>" {
		t.Fatalf("%q %v", f, ok)
	}
	// Offsets count UTF-8 bytes of the whole block.
	block := CFHTML([]byte("<i>é€</i>"))
	if want := "Version:0.9\r\nStartHTML:0000000105\r\nEndHTML:0000000185\r\nStartFragment:0000000139\r\nEndFragment:0000000151\r\n"; !strings.HasPrefix(string(block), want) || len(block) != 185 || string(block[139:151]) != "<i>é€</i>" {
		t.Fatalf("%d %q", len(block), block)
	}
	if _, ok := ParseCFHTML([]byte("Version:0.9\r\n<p>StartFragment:0 EndFragment:1</p>")); ok {
		t.Fatal("offsets read from the markup")
	}
	if _, ok := ParseCFHTML([]byte("StartFragment:9\nEndFragment:999999\n")); ok {
		t.Fatal("offsets past the end")
	}
}

func FuzzWindowsFormats(f *testing.F) {
	f.Add(DropFiles([]string{"a"}))
	f.Add(CFHTML([]byte("x")))
	f.Fuzz(func(t *testing.T, b []byte) {
		if len(ParseDropFiles(b)) > maxURIs {
			t.Fatal("too many")
		}
		if frag, ok := ParseCFHTML(b); ok && len(frag) > len(b) {
			t.Fatal("fragment")
		}
		UTF16String(b)
	})
}

func TestWindowsPaths(t *testing.T) {
	files, _ := parseURIList([]byte("file:///C:/a%20b/c.txt\r\nfile://server/share/d\r\nfile:////server/share/e\r\n"), true)
	want := []string{`C:\a b\c.txt`, `\\server\share\d`, `\\server\share\e`}
	if !slices.Equal(files, want) {
		t.Errorf("%q", files)
	}
}
