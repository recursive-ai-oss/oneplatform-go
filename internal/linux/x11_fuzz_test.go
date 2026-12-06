//go:build linux

package linux

import (
	"strings"
	"testing"
)

func FuzzParseXftDPI(f *testing.F) {
	f.Add("Xft.dpi:\t144\nXft.antialias: 1\n")
	f.Add("Xft.dpi: 1e400")
	f.Add("")
	f.Fuzz(func(t *testing.T, s string) {
		if d, ok := parseXftDPI(s); ok && (d < 48 || d > 1536) {
			t.Fatalf("dpi %v out of range", d)
		}
	})
}

func FuzzDecodeAtomList(f *testing.F) {
	f.Add([]byte{1, 0, 0, 0, 2, 0, 0, 0, 3}, false)
	f.Add(make([]byte, 4096), true)
	f.Fuzz(func(t *testing.T, data []byte, big bool) {
		if got := decodeAtomList(data, big); len(got) > maxOffered || len(got) > len(data)/4 {
			t.Fatalf("decoded %d atoms from %d bytes", len(got), len(data))
		}
	})
}

func TestParseXftDPI(t *testing.T) {
	d, ok := parseXftDPI("Xft.dpi:\t144\n")
	if !ok || d != 144 {
		t.Fatalf("got %v %v", d, ok)
	}
	if _, ok := parseXftDPI("Xft.dpi: 5"); ok {
		t.Fatal("accepted 5 dpi")
	}
}

func TestComposeSequences(t *testing.T) {
	var c composer
	// dead_acute (0xfe51) then c (0x63) gives c acute.
	if got := c.feed(0xfe51, ""); got != "" {
		t.Fatalf("dead key typed %q", got)
	}
	if got := c.feed(0x63, "c"); got != "ć" {
		t.Fatalf("dead_acute c = %q", got)
	}
	// Multi_key o c is the copyright sign.
	c.feed(keysymMultiKey, "")
	c.feed(0x6f, "o")
	if got := c.feed(0x63, "c"); got != "©" {
		t.Fatalf("Compose o c = %q", got)
	}
	// A key that is not part of a sequence passes through.
	if got := c.feed(0x61, "a"); got != "a" {
		t.Fatalf("plain a = %q", got)
	}
	if strings.Contains(composeData, "\x00") {
		t.Fatal("compose data has NUL")
	}
}
