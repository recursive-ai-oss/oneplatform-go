//go:build linux

package location_test

import (
	"context"
	"errors"
	"math"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"recursiveai.org/go/oneplatform/dbus"
	"recursiveai.org/go/oneplatform/internal/testbus"
	"recursiveai.org/go/oneplatform/location"
)

const (
	clientPath = dbus.ObjectPath("/org/freedesktop/GeoClue2/Client/1")
	fixPath    = dbus.ObjectPath("/org/freedesktop/GeoClue2/Location/1")
)

// geoclue stands in for the service; deny makes Start refuse.
func geoclue(t *testing.T, deny bool) (calls func() []string) {
	addr := testbus.Start(t)
	t.Setenv("DBUS_SYSTEM_BUS_ADDRESS", addr)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	c, err := dbus.Dial(ctx, addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	var mu sync.Mutex
	var seen []string
	note := func(s string) {
		mu.Lock()
		seen = append(seen, s)
		mu.Unlock()
	}
	export := func(path dbus.ObjectPath, iface dbus.Interface) {
		if err := c.Export(path, iface); err != nil {
			t.Fatal(err)
		}
	}
	export("/org/freedesktop/GeoClue2/Manager", dbus.Interface{Name: "org.freedesktop.GeoClue2.Manager", Methods: []dbus.Method{
		{Name: "GetClient", Out: []dbus.Arg{{Signature: "o"}}, Handler: func(*dbus.Message) ([]any, error) { return []any{clientPath}, nil }}}})
	export(clientPath, dbus.Interface{Name: "org.freedesktop.GeoClue2.Client", Methods: []dbus.Method{
		{Name: "Start", Handler: func(*dbus.Message) ([]any, error) {
			if deny {
				return nil, &dbus.Error{Name: "org.freedesktop.DBus.Error.AccessDenied", Text: "no"}
			}
			note("Start")
			go func() {
				_ = c.EmitSignal(ctx, clientPath, "org.freedesktop.GeoClue2.Client", "LocationUpdated", dbus.ObjectPath("/"), fixPath)
			}()
			return nil, nil
		}},
		{Name: "Stop", Handler: func(*dbus.Message) ([]any, error) { note("Stop"); return nil, nil }},
	}, Properties: []dbus.Property{
		{Name: "DesktopId", Signature: "s", Access: dbus.AccessReadWrite, Set: func(v dbus.Variant) error { note("DesktopId=" + v.Value.(string)); return nil }},
		{Name: "RequestedAccuracyLevel", Signature: "u", Access: dbus.AccessReadWrite, Set: func(dbus.Variant) error { return nil }},
	}})
	export(fixPath, dbus.Interface{Name: "org.freedesktop.GeoClue2.Location", Properties: properties()})
	if _, err := c.RequestName(ctx, "org.freedesktop.GeoClue2", 0); err != nil {
		t.Fatal(err)
	}
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), seen...)
	}
}

func properties() []dbus.Property {
	var out []dbus.Property
	for name, v := range map[string]float64{"Latitude": 51.5, "Longitude": -0.125, "Accuracy": 12.5, "Altitude": -math.MaxFloat64, "Speed": 1.5, "Heading": -1} {
		out = append(out, dbus.Property{Name: name, Signature: "d", Access: dbus.AccessRead, Get: func() (any, error) { return v, nil }})
	}
	stamp := dbus.Struct{uint64(oldFix.Unix()), uint64(0)}
	return append(out, dbus.Property{Name: "Timestamp", Signature: "(tt)", Access: dbus.AccessRead, Get: func() (any, error) { return stamp, nil }})
}

// oldFix is when the stand-ins say their position was taken.
var oldFix = time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC)

func TestCurrent(t *testing.T) {
	calls := geoclue(t, false)
	p, err := location.Current(context.Background(), location.Options{DesktopID: "org.example.Maps", Timeout: 10 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if p.Latitude != 51.5 || p.Longitude != -0.125 || p.Speed == nil || *p.Speed != 1.5 || p.Altitude != nil || p.Heading != nil {
		t.Fatalf("position %+v", p)
	}
	if got := calls(); !slices.Equal(got, []string{"DesktopId=org.example.Maps", "Start", "Stop"}) {
		t.Fatalf("calls %v", got)
	}
}

func TestRefused(t *testing.T) {
	geoclue(t, true)
	_, err := location.Current(context.Background(), location.Options{Timeout: 10 * time.Second})
	if !errors.Is(err, location.ErrPermissionDenied) {
		t.Fatalf("err = %v", err)
	}
}

// portal stands in for the location portal on a session bus of its own.
func portal(t *testing.T) {
	addr := testbus.Start(t)
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", addr)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	c, err := dbus.Dial(ctx, addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	const iface, desktop = "org.freedesktop.portal.Location", dbus.ObjectPath("/org/freedesktop/portal/desktop")
	session := dbus.ObjectPath("/org/freedesktop/portal/desktop/session/1")
	if err := c.Export(desktop, dbus.Interface{Name: iface, Methods: []dbus.Method{
		{Name: "CreateSession", In: []dbus.Arg{{Signature: "a{sv}"}}, Out: []dbus.Arg{{Signature: "o"}},
			Handler: func(*dbus.Message) ([]any, error) { return []any{session}, nil }},
		{Name: "Start", In: []dbus.Arg{{Signature: "o"}, {Signature: "s"}, {Signature: "a{sv}"}}, Out: []dbus.Arg{{Signature: "o"}},
			Handler: func(m *dbus.Message) ([]any, error) {
				var s dbus.ObjectPath
				var parent string
				var opts map[string]dbus.Variant
				if err := m.Store(&s, &parent, &opts); err != nil {
					return nil, err
				}
				token, _ := opts["handle_token"].Value.(string)
				request := dbus.ObjectPath("/org/freedesktop/portal/desktop/request/" +
					strings.ReplaceAll(strings.TrimPrefix(m.Sender, ":"), ".", "_") + "/" + token)
				go func() {
					_ = c.EmitSignal(ctx, request, "org.freedesktop.portal.Request", "Response", uint32(0), map[string]dbus.Variant{})
					_ = c.EmitSignal(ctx, desktop, iface, "LocationUpdated", s, map[string]dbus.Variant{
						"Latitude": {Sig: "d", Value: 48.25}, "Longitude": {Sig: "d", Value: 16.5}, "Accuracy": {Sig: "d", Value: 40.0},
						"Timestamp": {Sig: "(tt)", Value: dbus.Struct{uint64(oldFix.Unix()), uint64(0)}}})
				}()
				return []any{request}, nil
			}},
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.RequestName(ctx, "org.freedesktop.portal.Desktop", 0); err != nil {
		t.Fatal(err)
	}
}

func latitude(t *testing.T) float64 {
	t.Helper()
	p, err := location.Current(context.Background(), location.Options{Timeout: 10 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	return p.Latitude
}

func TestChoiceOfSource(t *testing.T) {
	t.Run("GeoClue first", func(t *testing.T) {
		t.Setenv("SNAP", "")
		geoclue(t, false)
		portal(t)
		if got := latitude(t); got != 51.5 {
			t.Fatalf("latitude %v, want GeoClue's", got)
		}
	})
	t.Run("portal in a sandbox", func(t *testing.T) {
		t.Setenv("SNAP", "/snap/example")
		geoclue(t, false)
		portal(t)
		if got := latitude(t); got != 48.25 {
			t.Fatalf("latitude %v, want the portal's", got)
		}
	})
	t.Run("portal without GeoClue", func(t *testing.T) {
		t.Setenv("SNAP", "")
		t.Setenv("DBUS_SYSTEM_BUS_ADDRESS", testbus.Start(t))
		portal(t)
		if got := latitude(t); got != 48.25 {
			t.Fatalf("latitude %v, want the portal's", got)
		}
	})
	t.Run("neither", func(t *testing.T) {
		t.Setenv("DBUS_SYSTEM_BUS_ADDRESS", testbus.Start(t))
		t.Setenv("DBUS_SESSION_BUS_ADDRESS", testbus.Start(t))
		_, err := location.Current(context.Background(), location.Options{Timeout: 10 * time.Second})
		if !errors.Is(err, location.ErrUnavailable) || !strings.Contains(err.Error(), "GeoClue2") || !strings.Contains(err.Error(), "portal.Location") {
			t.Fatalf("err = %v", err)
		}
	})
}

// A fix carries the time the service took it, so that a caller can tell a
// stale one.
func TestOldFixKeepsItsTime(t *testing.T) {
	for _, source := range []string{"GeoClue", "portal"} {
		t.Run(source, func(t *testing.T) {
			t.Setenv("SNAP", "")
			if source == "GeoClue" {
				geoclue(t, false)
			} else {
				t.Setenv("DBUS_SYSTEM_BUS_ADDRESS", testbus.Start(t))
				portal(t)
			}
			p, err := location.Current(context.Background(), location.Options{Timeout: 10 * time.Second})
			if err != nil || !p.Time.Equal(oldFix) {
				t.Fatalf("time %v, want %v (%v)", p.Time, oldFix, err)
			}
		})
	}
}
