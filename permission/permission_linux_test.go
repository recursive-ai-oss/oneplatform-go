//go:build linux && !android

package permission

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/oneplatform/dbus"
	"recursiveai.org/go/oneplatform/internal/portalreq"
	"recursiveai.org/go/oneplatform/internal/testbus"
)

// inSandbox makes the package believe it runs in a Flatpak, with a portal on a
// bus of its own that answers AccessCamera with code.
func inSandbox(t *testing.T, ctx context.Context, present bool, code uint32) {
	addr := testbus.Start(t)
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", addr)
	marker := filepath.Join(t.TempDir(), "flatpak-info")
	if err := os.WriteFile(marker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	old := sandboxFile
	sandboxFile = marker
	cameraGranted.Store(false)
	t.Cleanup(func() { sandboxFile = old; cameraGranted.Store(false) })

	c, err := dbus.Dial(ctx, addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	err = c.Export(portalreq.Path, dbus.Interface{Name: cameraIface,
		Methods: []dbus.Method{{Name: "AccessCamera", In: []dbus.Arg{{Signature: "a{sv}"}}, Out: []dbus.Arg{{Signature: "o"}},
			Handler: func(m *dbus.Message) ([]any, error) {
				var opts map[string]dbus.Variant
				if err := m.Store(&opts); err != nil {
					return nil, err
				}
				token, _ := opts["handle_token"].Value.(string)
				sender := strings.ReplaceAll(strings.TrimPrefix(m.Sender, ":"), ".", "_")
				path := dbus.ObjectPath("/org/freedesktop/portal/desktop/request/" + sender + "/" + token)
				go func() {
					_ = c.EmitSignal(ctx, path, "org.freedesktop.portal.Request", "Response", code, map[string]dbus.Variant{})
				}()
				return []any{path}, nil
			}}},
		Properties: []dbus.Property{{Name: "IsCameraPresent", Signature: "b", Access: dbus.AccessRead,
			Get: func() (any, error) { return present, nil }}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.RequestName(ctx, portalreq.Dest, 0); err != nil {
		t.Fatal(err)
	}
}

func TestSandboxCamera(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for _, tc := range []struct {
		name          string
		code          uint32
		want, checked Status
	}{
		{"allowed", 0, Granted, Granted},
		{"refused", 1, Denied, NotDetermined},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inSandbox(t, ctx, true, tc.code)
			if s, err := Check(ctx, Camera); err != nil || s != NotDetermined {
				t.Fatal("before:", s, err)
			}
			if s, err := Request(ctx, Camera); err != nil || s != tc.want {
				t.Fatal("request:", s, err)
			}
			if s, err := Check(ctx, Camera); err != nil || s != tc.checked {
				t.Fatal("after:", s, err)
			}
			if s, err := Check(ctx, Microphone); err != nil || s != Granted {
				t.Fatal("microphone:", s, err)
			}
		})
	}
	t.Run("no camera", func(t *testing.T) {
		inSandbox(t, ctx, false, 0)
		if _, err := Request(ctx, Camera); !errors.Is(err, ErrUnavailable) {
			t.Fatal(err)
		}
	})
}
