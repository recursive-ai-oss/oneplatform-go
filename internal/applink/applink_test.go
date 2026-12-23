package applink

import (
	"slices"
	"strings"
	"testing"
)

func FuzzScheme(f *testing.F) {
	for _, s := range []string{"myapp:x", "a:b", ":", "MYAPP:two", "x\x01:y"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, link string) {
		s, ok := Scheme(link)
		if ok && (len(link) > MaxLength || !strings.HasPrefix(strings.ToLower(link), s+":")) {
			t.Fatalf("%q accepted as %q", link, s)
		}
	})
}

func TestInArgs(t *testing.T) {
	got := InArgs([]string{"--x", "myapp:1", "MYAPP:2", "other:3", "myapp", "myapp:\n", "myapp:" + strings.Repeat("a", MaxLength)}, []string{"myapp"})
	if !slices.Equal(got, []string{"myapp:1", "MYAPP:2"}) {
		t.Fatal(got)
	}
}
