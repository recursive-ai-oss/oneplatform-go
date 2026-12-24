//go:build windows

package windows

import (
	"testing"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"
	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

// These call the message handlers on a window that was never created.
func TestKeyTakenByTheInputMethod(t *testing.T) {
	w := &win{b: &be{in: backend.NewInbox()}, scale: 1}
	const scanN = 0x31 << 16
	w.onKey(w32.VK_PROCESSKEY, scanN, true)
	w.onKey('N', scanN, true)
	var got []bool
	for _, e := range w.b.in.Take() {
		if k, ok := e.(event.Key); ok {
			got = append(got, k.Processed)
		}
	}
	if len(got) != 2 || !got[0] || got[1] {
		t.Fatalf("Processed = %v, want [true false]", got)
	}
}

func TestCompositionGivenUpIsEmptied(t *testing.T) {
	w := &win{b: &be{in: backend.NewInbox()}, scale: 1, composing: true, preedit: true}
	w.endComposition()
	w.endComposition()
	evs := w.b.in.Take()
	if len(evs) != 1 {
		t.Fatalf("events = %v, want one empty composition", evs)
	}
	if c, ok := evs[0].(event.Composition); !ok || c.Text != "" {
		t.Fatalf("event = %#v", evs[0])
	}
}
