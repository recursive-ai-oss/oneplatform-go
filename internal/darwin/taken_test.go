//go:build darwin && !ios && (amd64 || arm64)

package darwin

import (
	"testing"

	"recursiveai.org/go/oneplatform/event"
)

func TestTaken(t *testing.T) {
	const n, c, m = event.DragNone, event.DragCopy, event.DragMove
	for _, x := range []struct {
		answered, did event.DragAction
		finished      bool
		want          bool
	}{
		{m, m, true, true},
		{m, c, true, false},
		{m, n, true, false},
		{m, n, false, false},
		{c, c, true, true},
		{c, n, true, false},
		{c, n, false, true},
	} {
		if got := taken(x.answered, x.did, x.finished); got != x.want {
			t.Errorf("answered %v, did %v, finished %v: %v", x.answered, x.did, x.finished, got)
		}
	}
}
