package pointers

import (
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	const keyboard = "H: Handlers=kbd event0 \nB: PROP=0\n\n"
	const mouse = "H: Handlers=mouse0 event3 \nB: PROP=0\n\n"
	const screen = "H: Handlers=mouse1 event4 \nB: PROP=2\n\n"
	const pad = "B: PROP=5\nH: Handlers=mouse2 event5 \n"
	for _, c := range []struct {
		list         string
		mouse, touch bool
	}{
		{keyboard, false, false},
		{keyboard + mouse, true, false},
		{keyboard + screen, false, true},
		{screen + pad, true, true},
		{"H: Handlers=mouse7\nB: PROP=zz", true, false},
	} {
		if m, s := Parse(strings.NewReader(c.list)); m != c.mouse || s != c.touch {
			t.Errorf("Parse(%q) = %v, %v", c.list, m, s)
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add("H: Handlers=mouse0\nB: PROP=2\n\n")
	f.Fuzz(func(_ *testing.T, s string) { Parse(strings.NewReader(s)) })
}
