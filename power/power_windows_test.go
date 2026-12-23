//go:build windows

package power

import (
	"context"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

func TestWindowsMonitor(t *testing.T) {
	ctx := context.Background()
	events := make(chan Event, 8)
	m, err := Watch(ctx, func(e Event) { events <- e })
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	caps := m.Capabilities()
	percent, battery := m.Battery(ctx)
	t.Log("capabilities:", caps, "source:", m.Source(), "battery:", percent, battery)
	for _, c := range []Capability{CapInhibit, CapIdle, CapSleep, CapLock, CapSource} {
		if !slices.Contains(caps, c) {
			t.Error("missing capability", c)
		}
	}

	// The messages the system sends, sent to the monitor's own window.
	window := m.b.(*windows).loop.Window()
	for _, s := range []struct {
		msg  uint32
		wp   uintptr
		want Kind
	}{
		{wmPowerBroadcast, pbtSuspend, Suspending},
		{wmPowerBroadcast, pbtResumeAutomatic, Resumed},
		{wmWTSSessionChange, wtsLock, ScreenLocked},
		{wmWTSSessionChange, wtsUnlock, ScreenUnlocked},
	} {
		w32.SendMessage(window, s.msg, s.wp, 0)
		select {
		case e := <-events:
			if e.Kind != s.want {
				t.Errorf("got %v, want %v", e.Kind, s.want)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no event for", s.want)
		}
	}

	if idle, err := m.b.idle(ctx, 24*time.Hour); err != nil || idle {
		t.Error("idle for a day:", idle, err)
	}

	const reason = "oneplatform test hold"
	release, err := m.Inhibit(ctx, Display, reason)
	if err != nil {
		t.Fatal(err)
	}
	// Listing the requests needs an elevated process.
	list := func() (string, bool) {
		out, err := exec.Command("powercfg", "/requests").CombinedOutput()
		if err != nil {
			t.Logf("powercfg /requests: %v: %s", err, out)
		}
		return string(out), err == nil
	}
	if out, ok := list(); ok {
		t.Log(out)
		if !strings.Contains(out, reason) {
			t.Error("the hold is not listed")
		}
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
	if err := release(); err != nil {
		t.Fatal("a second release:", err)
	}
	if out, ok := list(); ok && strings.Contains(out, reason) {
		t.Error("the hold is still listed")
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
}
