package oneplatform

import (
	"testing"

	"recursiveai.org/go/oneplatform/gamepad"
)

func TestPadSourceClose(t *testing.T) {
	woke := 0
	s, err := openPads(func() { woke++ }, gamepad.WithDeviceDirectory(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	if s == nil {
		t.Skip("this system has no gamepad reader")
	}
	for range 2 {
		if err := s.close(); err != nil {
			t.Fatal(err)
		}
	}
	if woke != 0 {
		t.Errorf("woke %d times with no pads", woke)
	}
}

// Asking for gamepads is enough to have them, where the system can read them.
func TestGamepadDevicesOption(t *testing.T) {
	for _, on := range []bool{false, true} {
		app, err := New(WithBackend(BackendHeadless), WithGamepadDevices(on))
		if err != nil {
			t.Fatal(err)
		}
		probe, err := openPads(func() {})
		if err != nil {
			t.Fatal(err)
		}
		if probe != nil {
			probe.close()
		}
		if got, want := app.Gamepads() != nil, on && probe != nil; got != want {
			t.Errorf("on %v: a gamepad manager %v, want %v", on, got, want)
		}
		app.Close()
	}
}
