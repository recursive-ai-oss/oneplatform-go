package windows

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func u16le(s string) []byte {
	var out []byte
	for _, r := range s {
		if r >= 0x10000 {
			r -= 0x10000
			hi, lo := 0xD800+(r>>10), 0xDC00+(r&0x3FF)
			out = append(out, byte(hi), byte(hi>>8), byte(lo), byte(lo>>8))
			continue
		}
		out = append(out, byte(r), byte(r>>8))
	}
	return out
}

func TestDecodeUTF16Text(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"plain", "hello", "hello"},
		{"astral", "a\U0001F600b", "a\U0001F600b"},
		{"nul ends the text", "hi\x00h", "hi"},
		{"empty", "", ""},
	} {
		if got := decodeUTF16Text(u16le(c.in)); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	if got := decodeUTF16Text([]byte{0x00, 0xD8, 'a', 0}); got != "\uFFFD"+"a" {
		t.Errorf("lone surrogate: got %q", got)
	}
	if got := decodeUTF16Text([]byte{'a'}); got != "" {
		t.Errorf("odd byte count: got %q", got)
	}
}

func TestDecodeUTF16TextLimit(t *testing.T) {
	over := strings.Repeat("a", maxClipText+1)
	if got := decodeUTF16Text(u16le(over)); got != "" {
		t.Errorf("text over the limit read back with %d bytes", len(got))
	}
	if got := decodeUTF16Text(u16le(over[:maxClipText])); len(got) != maxClipText {
		t.Errorf("text at the limit lost: %d bytes", len(got))
	}
}

func FuzzDecodeUTF16Text(f *testing.F) {
	f.Add(u16le("hi\x00"))
	f.Add([]byte{0x00, 0xD8})
	f.Fuzz(func(t *testing.T, raw []byte) {
		s := decodeUTF16Text(raw)
		if !utf8.ValidString(s) || len(s) > maxClipText {
			t.Fatalf("invalid result %q", s)
		}
	})
}
