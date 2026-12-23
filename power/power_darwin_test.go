//go:build darwin && !ios && (amd64 || arm64)

package power_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
	"recursiveai.org/go/oneplatform/power"
)

// AppKit's notifications belong to the first thread, which TestMain keeps.
var mainThread = make(chan func())

func init() { runtime.LockOSThread() }

func TestMain(m *testing.M) {
	done := make(chan int)
	go func() { done <- m.Run() }()
	for {
		select {
		case f := <-mainThread:
			f()
		case code := <-done:
			os.Exit(code)
		}
	}
}

func onMain(f func()) {
	done := make(chan struct{})
	mainThread <- func() { defer close(done); ns.Pool(f) }
	<-done
}

func watch(t *testing.T, handler func(power.Event)) *power.Monitor {
	t.Helper()
	var m *power.Monitor
	var err error
	onMain(func() { m, err = power.Watch(context.Background(), handler) })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { onMain(func() { _ = m.Close() }) })
	return m
}

// assertions is what pmset lists for this process.
func assertions(t *testing.T) string {
	t.Helper()
	out, err := exec.Command("pmset", "-g", "assertions").Output()
	if err != nil {
		t.Fatal(err)
	}
	var mine []string
	for _, line := range strings.Split(string(out), "\n") {
		if strings.Contains(line, fmt.Sprintf("pid %d(", os.Getpid())) {
			mine = append(mine, strings.TrimSpace(line))
		}
	}
	return strings.Join(mine, "\n")
}

func TestHoldsArePowerAssertions(t *testing.T) {
	m := watch(t, nil)
	for _, c := range []struct {
		hold   power.Hold
		kind   string
		reason string
	}{
		{power.Sleep, "PreventUserIdleSystemSleep", "kit-sleep-hold"},
		{power.Display, "PreventUserIdleDisplaySleep", "kit-display-hold"},
		{power.Sleep, "PreventUserIdleSystemSleep", strings.Repeat("long ", 50)},
	} {
		release, err := m.Inhibit(context.Background(), c.hold, c.reason)
		if err != nil {
			t.Fatal(err)
		}
		held := assertions(t)
		t.Logf("held:\n%s", held)
		if !strings.Contains(held, c.kind) || !strings.Contains(held, c.reason[:14]) {
			t.Errorf("no %s assertion named %.14q:\n%s", c.kind, c.reason, held)
		}
		if err := release(); err != nil {
			t.Error(err)
		}
		if err := release(); err != nil {
			t.Error("a second release:", err)
		}
		left := assertions(t)
		t.Logf("after release: %q", left)
		if strings.Contains(left, c.kind) {
			t.Errorf("still held:\n%s", left)
		}
	}
}

func TestWhatTheMachineSays(t *testing.T) {
	events := make(chan power.Event, 8)
	m := watch(t, func(e power.Event) { events <- e })
	caps := m.Capabilities()
	percent, ok := m.Battery(context.Background())
	t.Log("capabilities", caps, "source", m.Source(), "battery", percent, ok)
	for _, c := range []power.Capability{power.CapInhibit, power.CapIdle, power.CapSleep, power.CapLock, power.CapSource} {
		if !slices.Contains(caps, c) {
			t.Error("no capability", c)
		}
	}
	// Posted to this process's own centre: the machine stays awake and no
	// other program hears it.
	for _, c := range []struct {
		name string
		want power.Kind
	}{{"NSWorkspaceWillSleepNotification", power.Suspending}, {"NSWorkspaceDidWakeNotification", power.Resumed}} {
		onMain(func() {
			center := ns.Send(ns.Send(ns.Class("NSWorkspace"), "sharedWorkspace"), "notificationCenter")
			ns.Send(center, "postNotificationName:object:", ns.Constant(c.name), 0)
		})
		select {
		case e := <-events:
			if e.Kind != c.want {
				t.Errorf("%s: event %s", c.name, e.Kind)
			}
		case <-time.After(5 * time.Second):
			t.Error(c.name, "reported nothing")
		}
	}
}
