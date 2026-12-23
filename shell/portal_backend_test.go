package shell_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/oneplatform/dbus"
	"recursiveai.org/go/oneplatform/shell"
)

// A frontend with no backend accepts a request and never answers it, so the
// call has to fail at once instead of waiting for a dialog that will not come.
func TestPortalWithoutBackend(t *testing.T) {
	addr := startBus(t)
	srv, err := dbus.Dial(ctx5(t), addr)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	if _, err := srv.RequestName(ctx5(t), "org.freedesktop.portal.Desktop", 0); err != nil {
		t.Fatal(err)
	}
	d, err := shell.Open(ctx5(t), shell.WithBusAddress(addr))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, err = d.OpenFile(ctx, shell.FileDialog{CurrentFilter: -1})
	var ue *shell.UnavailableError
	if !errors.As(err, &ue) || !strings.Contains(ue.Requirement, "org.freedesktop.impl.portal.") {
		t.Fatalf("err = %v", err)
	}
	if d.PortalAvailable(ctx, shell.FileChooserPortal) {
		t.Error("a portal with no backend is reported as available")
	}
}
