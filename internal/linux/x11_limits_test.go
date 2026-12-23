//go:build linux

package linux

import (
	"slices"
	"testing"

	"recursiveai.org/go/oneplatform/internal/backend"
)

// WM_NORMAL_HINTS is in the server's pixels: the logical limits are scaled.
func TestSizeHintsUnit(t *testing.T) {
	s := backend.WindowSpec{Resizable: true, Pixels: true, MinW: 300, MinH: 200, MaxW: 600, MaxH: 400}
	w := &x11Win{spec: s, scale: 1.5}
	// ICCCM 4.1.2.3: min_width to max_height are words 5 to 8.
	want := []uint32{450, 300, 900, 600}
	if got := w.sizeHints(s.Limits())[5:9]; !slices.Equal(got, want) {
		t.Errorf("limits %v, want %v", got, want)
	}
}
