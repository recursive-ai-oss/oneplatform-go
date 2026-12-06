//go:build linux

package gamepad

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Files that are not input devices are skipped: no pad appears, nothing hangs, and Close ends the event channel.
func TestManagerIgnoresNonDevices(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "event0"), []byte("not a device"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "mouse0"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := NewManager(WithDeviceDirectory(dir))
	if err != nil {
		t.Fatal(err)
	}
	m.Rescan()
	if n := len(m.Pads()); n != 0 {
		t.Errorf("%d pads from files that are not devices", n)
	}
	if m.Rumble(0, 1, 1, time.Second) {
		t.Error("rumble on a pad that is not there reported true")
	}
	if _, ok := m.Pad(0); ok {
		t.Error("pad 0 exists")
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case _, open := <-m.Events():
		if open {
			t.Error("event after Close")
		}
	case <-time.After(2 * time.Second):
		t.Error("Events not closed by Close")
	}
	if err := m.Close(); err != nil {
		t.Errorf("second Close: %v", err)
	}
}

func TestManagerMissingDirectory(t *testing.T) {
	m, err := NewManager(WithDeviceDirectory(filepath.Join(t.TempDir(), "absent")))
	if err != nil {
		t.Skipf("a missing directory is an error here: %v", err)
	}
	defer m.Close()
	if len(m.Pads()) != 0 {
		t.Error("pads from nowhere")
	}
}
