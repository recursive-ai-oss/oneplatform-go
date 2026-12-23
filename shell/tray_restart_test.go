package shell_test

import (
	"errors"
	"testing"
	"time"

	"recursiveai.org/go/oneplatform/dbus"
	"recursiveai.org/go/oneplatform/shell"
)

// A tray host that restarts can own its name before it answers: the icon's
// registration is tried again.
func TestTrayRegistersAgainWithASlowWatcher(t *testing.T) {
	addr := startBus(t)
	old := dial(t, addr)
	first := make(chan struct{}, 4)
	err := old.Export("/StatusNotifierWatcher", dbus.Interface{Name: "org.kde.StatusNotifierWatcher",
		Methods: []dbus.Method{{Name: "RegisterStatusNotifierItem", In: []dbus.Arg{{Signature: "s"}}, Handler: func(*dbus.Message) ([]any, error) {
			first <- struct{}{}
			return nil, nil
		}}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.RequestName(ctx5(t), "org.kde.StatusNotifierWatcher", 0); err != nil {
		t.Fatal(err)
	}
	d, err := shell.Open(ctx5(t), shell.WithBusAddress(addr))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, err := d.NewTray(ctx5(t), shell.TrayOptions{ID: "app"}); err != nil {
		t.Fatal(err)
	}
	<-first

	next := dial(t, addr)
	calls, got := 0, make(chan struct{}, 1)
	err = next.Export("/StatusNotifierWatcher", dbus.Interface{Name: "org.kde.StatusNotifierWatcher",
		Methods: []dbus.Method{{Name: "RegisterStatusNotifierItem", In: []dbus.Arg{{Signature: "s"}}, Handler: func(*dbus.Message) ([]any, error) {
			if calls++; calls < 3 {
				return nil, errors.New("not ready")
			}
			got <- struct{}{}
			return nil, nil
		}}}})
	if err != nil {
		t.Fatal(err)
	}
	// The name is still the first watcher's: queue behind it, then let it go.
	if _, err := next.RequestName(ctx5(t), "org.kde.StatusNotifierWatcher", 0); err != nil {
		t.Fatal(err)
	}
	old.Close()
	select {
	case <-got:
	case <-time.After(5 * time.Second):
		t.Fatal("the icon was not registered again")
	}
}
