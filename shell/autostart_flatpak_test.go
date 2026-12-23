package shell

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"recursiveai.org/go/oneplatform/dbus"
	"recursiveai.org/go/oneplatform/internal/testbus"
)

func TestAutostartInFlatpakAsksThePortal(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Flatpak is a Linux sandbox")
	}
	addr := testbus.Start(t)
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", addr)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Cleanup(func(old func() bool) func() { return func() { flatpak = old } }(flatpak))
	flatpak = func() bool { return true }

	srv, err := dbus.Dial(t.Context(), addr)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	asked := make(chan map[string]dbus.Variant, 4)
	var allow atomic.Bool
	allow.Store(true)
	err = srv.Export(portalPath, dbus.Interface{Name: "org.freedesktop.portal.Background", Methods: []dbus.Method{{
		Name: "RequestBackground", In: []dbus.Arg{{Signature: "s"}, {Signature: "a{sv}"}}, Out: []dbus.Arg{{Signature: "o"}},
		Handler: func(m *dbus.Message) ([]any, error) {
			var parent string
			var opts map[string]dbus.Variant
			if err := m.Store(&parent, &opts); err != nil {
				return nil, err
			}
			asked <- opts
			token, _ := opts["handle_token"].Value.(string)
			path := dbus.ObjectPath("/org/freedesktop/portal/desktop/request/" +
				strings.ReplaceAll(strings.TrimPrefix(m.Sender, ":"), ".", "_") + "/" + token)
			start, _ := opts["autostart"].Value.(bool)
			res := map[string]dbus.Variant{"autostart": bv(start && allow.Load())}
			go srv.EmitSignal(t.Context(), path, requestIface, "Response", uint32(0), res)
			return []any{path}, nil
		}}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{portalService, "org.freedesktop.impl.portal.desktop.test"} {
		if _, err := srv.RequestName(t.Context(), name, 0); err != nil {
			t.Fatal(err)
		}
	}

	a := Autostart{ID: "org.example.Box", Executable: "/app/bin/box", Args: []string{"--hidden"}}
	if err := EnableAutostart(a); err != nil {
		t.Fatal(err)
	}
	opts := <-asked
	if line := fmt.Sprint(opts["commandline"].Value); line != "[/app/bin/box --hidden]" {
		t.Errorf("commandline %v", opts["commandline"].Value)
	}
	if on, err := AutostartEnabled(a.ID); !on || err != nil {
		t.Errorf("enabled = %v, %v", on, err)
	}
	if err := DisableAutostart(a.ID); err != nil {
		t.Fatal(err)
	}
	if opts := <-asked; opts["autostart"].Value != false {
		t.Errorf("disable asked %v", opts["autostart"].Value)
	}
	allow.Store(false)
	if err := EnableAutostart(a); !errors.Is(err, ErrCanceled) {
		t.Errorf("refused: %v", err)
	}
	if on, _ := AutostartEnabled(a.ID); on {
		t.Error("a refused entry was recorded")
	}
}
