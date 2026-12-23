package windows

import (
	"bytes"
	"slices"
	"testing"
)

func TestBadgePixels(t *testing.T) {
	if !slices.Equal(badgeText(9), []int{9}) || !slices.Equal(badgeText(10), []int{9, 10}) {
		t.Error("text")
	}
	for _, size := range []int{16, 20, 24, 32, 48} {
		p := badgePixels(12, size)
		if len(p) != size*size*4 {
			t.Fatal("length")
		}
		if p[3] != 0 {
			t.Errorf("size %d: the corner is not clear", size)
		}
		if !bytes.Contains(p, []byte{255, 255, 255, 255}) || !bytes.Contains(p, []byte{0x23, 0x11, 0xe8, 255}) {
			t.Errorf("size %d: want white digits on red", size)
		}
		if bytes.Equal(p, badgePixels(3, size)) {
			t.Errorf("size %d: 3 and 9+ look alike", size)
		}
	}
}
