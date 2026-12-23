//go:build linux

package wlbackend

import (
	"testing"

	"recursiveai.org/go/oneplatform/event"
)

// wl_data_source.dnd_finished tells a source to delete what it moved, so a
// move is only confirmed when the program did move.
func TestFinished(t *testing.T) {
	for _, c := range []struct {
		answered, did event.DragAction
		want          bool
	}{
		{event.DragMove, event.DragMove, true},
		{event.DragMove, event.DragCopy, false},
		{event.DragMove, event.DragNone, false},
		{event.DragCopy, event.DragCopy, true},
		{event.DragCopy, event.DragNone, false},
	} {
		if got := finished(c.answered, c.did); got != c.want {
			t.Errorf("answered %v, did %v: %v", c.answered, c.did, got)
		}
	}
}
