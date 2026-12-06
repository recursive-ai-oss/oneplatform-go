//go:build linux

package wl

import (
	"bytes"
	"strings"
	"testing"
)

// A keymap whose claimed size exceeds the bound is refused before anything
// is allocated.
func TestKeymapSizeBound(t *testing.T) {
	for _, size := range []uint32{0, maxKeymapBytes + 1, 1 << 31, 1<<32 - 1} {
		if _, err := readKeymap(strings.NewReader("xkb_keymap {};"), size); err == nil {
			t.Errorf("size %d accepted", size)
		}
	}
}

// A claimed size larger than the data is an error, not a hang or a panic.
func TestKeymapShort(t *testing.T) {
	if _, err := readKeymap(strings.NewReader("xkb_keymap {"), 4096); err == nil {
		t.Fatal("short keymap accepted")
	}
}

func FuzzReadKeymap(f *testing.F) {
	f.Add([]byte("xkb_keymap {\n xkb_keycodes \"x\" { minimum = 8; maximum = 255; <ESC> = 9; };\n xkb_types \"x\" { };\n xkb_compat \"x\" { };\n xkb_symbols \"x\" { key <ESC> { [ Escape ] }; };\n};\n\x00"))
	f.Add([]byte{})
	f.Add(bytes.Repeat([]byte{'{'}, 4096))
	f.Fuzz(func(t *testing.T, b []byte) {
		if len(b) > maxKeymapBytes {
			return
		}
		_, _ = readKeymap(bytes.NewReader(b), uint32(len(b)))
	})
}

// Mime lists from a hostile client are bounded.
func TestOfferBounds(t *testing.T) {
	var o offerState
	for i := 0; i < 10*maxOfferMIMEs; i++ {
		o.add("text/x-" + strings.Repeat("a", i%8))
	}
	o.add(strings.Repeat("m", maxMIMELen+1))
	if len(o.mimes) != maxOfferMIMEs {
		t.Fatalf("kept %d types, want %d", len(o.mimes), maxOfferMIMEs)
	}
}

func FuzzOfferMIMEs(f *testing.F) {
	f.Add("text/plain;charset=utf-8", 3)
	f.Add("", 1000)
	f.Fuzz(func(t *testing.T, m string, n int) {
		var o offerState
		for i := 0; i < n%2000; i++ {
			o.add(m)
		}
		if len(o.mimes) > maxOfferMIMEs {
			t.Fatalf("%d types kept", len(o.mimes))
		}
		for _, s := range o.mimes {
			if len(s) > maxMIMELen {
				t.Fatalf("type of %d bytes kept", len(s))
			}
		}
	})
}

func TestClipString(t *testing.T) {
	s := strings.Repeat("é", maxIMEString) // 2 bytes each
	out := clipString(s)
	if len(out) > maxIMEString || len(out)%2 != 0 {
		t.Fatalf("clipped to %d bytes", len(out))
	}
}

func TestHitTest(t *testing.T) {
	const sw, sh = 400, 300
	cases := []struct {
		x, y float64
		want hit
		edge uint32
	}{
		{200, 100, hitContent, 0},
		{200, 15, hitTitle, 0},
		{sw - 10, 15, hitClose, 0},
		{sw - 10 - csdButton, 15, hitMaximize, 0},
		{sw - 10 - 2*csdButton, 15, hitMinimize, 0},
		{1, 100, hitEdge, 4},
		{sw - 2, 100, hitEdge, 8},
		{200, sh - 2, hitEdge, 2},
		{1, 1, hitEdge, 5},
		{sw - 1, sh - 1, hitEdge, 10},
		{-1, 5, hitNone, 0},
	}
	for _, c := range cases {
		got, edge := hitTest(c.x, c.y, sw, sh, false)
		if got != c.want || edge != c.edge {
			t.Errorf("hitTest(%v,%v) = %v,%d want %v,%d", c.x, c.y, got, edge, c.want, c.edge)
		}
	}
	// Maximised windows have no resize bands.
	if h, _ := hitTest(1, 100, sw, sh, true); h != hitContent {
		t.Errorf("maximised edge = %v", h)
	}
}

func TestDrawFrameBounds(t *testing.T) {
	for _, scale := range []float64{1, 1.25, 1.5, 2, 3} {
		w, h := int(400*scale), int(300*scale)
		pix := make([]byte, w*4*h)
		drawFrame(pix, w*4, w, h, scale, true, false, true, "Title") // must stay inside pix
		drawFrame(pix, w*4, w, h, scale, false, true, false, "A long title that cannot possibly fit")
	}
}

func TestClampCursor(t *testing.T) {
	for _, c := range []struct {
		in   int32
		n    int
		want int
	}{{-5, 3, 0}, {2, 3, 2}, {9, 3, 3}} {
		if got := clampCursor(c.in, c.n); got != c.want {
			t.Errorf("clampCursor(%d,%d)=%d", c.in, c.n, got)
		}
	}
}

func TestFormatTable(t *testing.T) {
	tab := make([]byte, 32)
	copy(tab, []byte{'A', 'R', '2', '4', 0, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0x02}) // format, pad, modifier
	copy(tab[16:], []byte{'X', 'R', '2', '4', 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0})
	got := readFormatTable(bytes.NewReader(tab), uint32(len(tab)))
	if len(got) != 2 || got[0].Fourcc != 0x34325241 || got[0].Modifier != 0x0200000000000001 || got[1].Fourcc != 0x34325258 {
		t.Fatalf("%+v", got)
	}
	// A table cut short keeps its whole entries; an absurd size is refused.
	if got := readFormatTable(bytes.NewReader(tab[:20]), 32); len(got) != 1 {
		t.Fatalf("short table: %d entries", len(got))
	}
	if got := readFormatTable(bytes.NewReader(tab), 1<<31); got != nil {
		t.Fatal("huge table accepted")
	}
}

func FuzzFormatTable(f *testing.F) {
	f.Add([]byte{1, 2, 3, 4, 0, 0, 0, 0, 5, 6, 7, 8, 9, 10, 11, 12}, uint32(16))
	f.Fuzz(func(t *testing.T, b []byte, size uint32) {
		if got := readFormatTable(bytes.NewReader(b), size); len(got) > maxFormatTable/16 {
			t.Fatal("too many entries")
		}
	})
}
