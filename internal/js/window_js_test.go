package jsbackend

import (
	"syscall/js"
	"testing"

	"recursiveai.org/go/oneplatform/internal/backend"
)

// A page cannot minimize its browser, and pointer lock is only there where the
// API is.
func TestWindowCapabilities(t *testing.T) {
	var w backend.Window = &window{canvas: js.ValueOf(map[string]any{})}
	if m, ok := w.(backend.Minimizable); !ok || m.CanMinimize() {
		t.Error("CanMinimize must be false")
	}
	if w.(backend.CursorLocker).CanLockCursor() {
		t.Error("CanLockCursor without requestPointerLock")
	}
}
