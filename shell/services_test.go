package shell_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"recursiveai.org/go/oneplatform/dbus"
	"recursiveai.org/go/oneplatform/shell"
)

func recv[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v, ok := <-ch:
		if !ok {
			t.Fatal("channel closed")
		}
		return v
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for an event")
	}
	panic("unreachable")
}

func TestSingleInstanceHandsOver(t *testing.T) {
	addr := startBus(t)
	one, err := shell.Acquire(ctx5(t), "org.example.My-App", nil, shell.WithInstanceBusAddress(addr))
	if err != nil || !one.Primary() {
		t.Fatalf("first: %v primary=%v", err, one != nil && one.Primary())
	}
	if one.Path() != "/org/example/My_App" {
		t.Fatalf("path %q", one.Path())
	}
	two, err := shell.Acquire(ctx5(t), "org.example.My-App", []string{"--flag", "plain"}, shell.WithInstanceBusAddress(addr), shell.WithActivationToken("tok"))
	if err != nil || two.Primary() {
		t.Fatalf("second: %v", err)
	}
	a := recv(t, one.Events())
	if a.Kind != shell.ActivateRequest || len(a.Args) != 2 || a.Args[1] != "plain" || a.ActivationToken != "tok" {
		t.Fatalf("activation %+v", a)
	}
	three, _ := shell.Acquire(ctx5(t), "org.example.My-App", []string{"file:///tmp/a", "x"}, shell.WithInstanceBusAddress(addr))
	a = recv(t, one.Events())
	if a.Kind != shell.OpenRequest || len(a.URIs) != 1 || a.URIs[0] != "file:///tmp/a" {
		t.Fatalf("open %+v", a)
	}
	_ = three
	// Releasing frees the name for the next claim.
	one.Close()
	four, err := shell.Acquire(ctx5(t), "org.example.My-App", nil, shell.WithInstanceBusAddress(addr))
	if err != nil || !four.Primary() {
		t.Fatalf("after release: %v", err)
	}
	four.Close()
	if _, ok := <-four.Events(); ok {
		t.Fatal("events not closed")
	}
}

func TestSingleInstanceRejectsBadID(t *testing.T) {
	_, err := shell.Acquire(ctx5(t), "not a bus name", nil, shell.WithInstanceBusAddress("unix:path=/nonexistent"))
	if !errors.Is(err, shell.ErrInvalidID) {
		t.Fatalf("err = %v", err)
	}
}

func TestLocalInstance(t *testing.T) {
	dir, err := shortTemp("shellrt-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	t.Setenv("XDG_RUNTIME_DIR", dir)
	one, err := shell.AcquireLocal(ctx5(t), "org.example.Notes", nil)
	if err != nil || !one.Primary() {
		t.Fatalf("first: %v", err)
	}
	two, err := shell.AcquireLocal(ctx5(t), "org.example.Notes", []string{"two", "--x"})
	if err != nil || two.Primary() {
		t.Fatalf("second: %v", err)
	}
	a := recv(t, one.Events())
	if len(a.Args) != 2 || a.Args[0] != "two" {
		t.Fatalf("activation %+v", a)
	}
	one.Close()
	// A stale socket left by a crash is replaced.
	sock := filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), "org.example.Notes.sock")
	if err := os.WriteFile(sock, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	three, err := shell.AcquireLocal(ctx5(t), "org.example.Notes", nil)
	if err != nil || !three.Primary() {
		t.Fatalf("after stale socket: %v", err)
	}
	three.Close()
}

// fakeNotifications serves org.freedesktop.Notifications.
func fakeNotifications(t *testing.T, addr string) (calls chan []any, c *dbus.Conn) {
	c = dial(t, addr)
	calls = make(chan []any, 8)
	err := c.Export("/org/freedesktop/Notifications", dbus.Interface{
		Name: "org.freedesktop.Notifications",
		Methods: []dbus.Method{
			{Name: "Notify", In: []dbus.Arg{{Signature: "s"}, {Signature: "u"}, {Signature: "s"}, {Signature: "s"}, {Signature: "s"}, {Signature: "as"}, {Signature: "a{sv}"}, {Signature: "i"}},
				Out: []dbus.Arg{{Signature: "u"}}, Handler: func(m *dbus.Message) ([]any, error) {
					var app, icon, sum, body string
					var rep uint32
					var actions []string
					var hints map[string]dbus.Variant
					var to int32
					if err := m.Store(&app, &rep, &icon, &sum, &body, &actions, &hints, &to); err != nil {
						return nil, err
					}
					calls <- []any{app, rep, sum, actions, hints}
					return []any{uint32(7)}, nil
				}},
			{Name: "GetCapabilities", Out: []dbus.Arg{{Signature: "as"}}, Handler: func(*dbus.Message) ([]any, error) { return []any{[]string{"actions", "body"}}, nil }},
			{Name: "CloseNotification", In: []dbus.Arg{{Signature: "u"}}, Handler: func(m *dbus.Message) ([]any, error) {
				calls <- []any{"close"}
				return nil, nil
			}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.RequestName(ctx5(t), "org.freedesktop.Notifications", 0); err != nil {
		t.Fatal(err)
	}
	return
}

func TestLegacyNotifications(t *testing.T) {
	addr := startBus(t)
	calls, srv := fakeNotifications(t, addr)
	d, err := shell.Open(ctx5(t), shell.WithBusAddress(addr), shell.WithAppName("myapp"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	b, err := d.NotificationBackend(ctx5(t))
	if err != nil || b != shell.BackendFreedesktop {
		t.Fatalf("backend %v %v", b, err)
	}
	if caps, err := d.NotificationCapabilities(ctx5(t)); err != nil || len(caps) != 2 {
		t.Fatalf("capabilities %v %v", caps, err)
	}
	evs := d.NotificationEvents()
	n := shell.Notification{ID: "n1", Title: "T", Urgency: shell.UrgencyUrgent, Actions: []shell.NotificationAction{{ID: "yes", Label: "Yes"}}}
	if err := d.Notify(ctx5(t), n); err != nil {
		t.Fatal(err)
	}
	c := recv(t, calls)
	if c[0] != "myapp" || c[1] != uint32(0) || c[2] != "T" {
		t.Fatalf("call %v", c)
	}
	hints := c[4].(map[string]dbus.Variant)
	if hints["urgency"].Value != uint8(2) {
		t.Fatalf("urgency hint %v", hints["urgency"])
	}
	// The same ID replaces.
	d.Notify(ctx5(t), n)
	if c := recv(t, calls); c[1] != uint32(7) {
		t.Fatalf("replace id %v", c[1])
	}
	// An action and the close that follows reach the channel in order.
	srv.EmitSignal(ctx5(t), "/org/freedesktop/Notifications", "org.freedesktop.Notifications", "ActionInvoked", uint32(7), "yes")
	srv.EmitSignal(ctx5(t), "/org/freedesktop/Notifications", "org.freedesktop.Notifications", "NotificationClosed", uint32(7), uint32(2))
	if e := recv(t, evs); e.ID != "n1" || e.Action != "yes" {
		t.Fatalf("event %+v", e)
	}
	if e := recv(t, evs); !e.Closed || e.Reason != shell.CloseDismissed {
		t.Fatalf("event %+v", e)
	}
	d.CloseNotification(ctx5(t), "n1")
	if c := recv(t, calls); c[0] != "close" {
		t.Fatalf("close call %v", c)
	}
}

func TestNotificationsUnavailable(t *testing.T) {
	d, _ := shell.Open(ctx5(t), shell.WithBusAddress(startBus(t)))
	defer d.Close()
	err := d.Notify(ctx5(t), shell.Notification{ID: "x", Title: "T"})
	if !errors.Is(err, shell.ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
}

// fakePortal serves the Request protocol for a FileChooser: it answers the
// call with the handle path and sends Response on it.
func TestFileDialogRequestFlow(t *testing.T) {
	addr := startBus(t)
	srv := dial(t, addr)
	got := make(chan map[string]dbus.Variant, 1)
	err := srv.Export("/org/freedesktop/portal/desktop", dbus.Interface{
		Name: "org.freedesktop.portal.FileChooser",
		Methods: []dbus.Method{{Name: "OpenFile", In: []dbus.Arg{{Signature: "s"}, {Signature: "s"}, {Signature: "a{sv}"}}, Out: []dbus.Arg{{Signature: "o"}},
			Handler: func(m *dbus.Message) ([]any, error) {
				var parent, title string
				var opts map[string]dbus.Variant
				m.Store(&parent, &title, &opts)
				got <- opts
				tok, _ := opts["handle_token"].Value.(string)
				sender := m.Sender[1:]
				path := "/org/freedesktop/portal/desktop/request/" + replaceDots(sender) + "/" + tok
				go srv.EmitSignal(context.Background(), dbus.ObjectPath(path), "org.freedesktop.portal.Request", "Response",
					uint32(0), map[string]dbus.Variant{"uris": {Sig: "as", Value: []string{"file:///tmp/caf%C3%A9.txt"}}})
				return []any{dbus.ObjectPath(path)}, nil
			}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	srv.RequestName(ctx5(t), "org.freedesktop.portal.Desktop", 0)
	srv.RequestName(ctx5(t), portalBackendName, 0)
	d, _ := shell.Open(ctx5(t), shell.WithBusAddress(addr))
	defer d.Close()
	sel, err := d.OpenFile(ctx5(t), shell.FileDialog{Title: "T", StartDir: "/var/tmp", CurrentFilter: -1,
		Filters: []shell.FileFilter{{Name: "Images", MIMETypes: []string{"image/png"}, Globs: []string{"*.png"}}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(sel.Paths) != 1 || sel.Paths[0] != "/tmp/café.txt" {
		t.Fatalf("selection %+v", sel)
	}
	opts := <-got
	if opts["modal"].Value != true || opts["multiple"].Value != false || opts["directory"].Value != false {
		t.Fatalf("options %v", opts)
	}
	if b, _ := opts["current_folder"].Value.([]byte); string(b) != "/var/tmp\x00" {
		t.Fatalf("current_folder %q", b)
	}
}

func replaceDots(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c == '.' {
			b[i] = '_'
		}
	}
	return string(b)
}

func TestFileDialogCancelledContextClosesRequest(t *testing.T) {
	addr := startBus(t)
	srv := dial(t, addr)
	closed := make(chan struct{}, 1)
	srv.Export("/org/freedesktop/portal/desktop", dbus.Interface{
		Name: "org.freedesktop.portal.FileChooser",
		Methods: []dbus.Method{{Name: "OpenFile", In: []dbus.Arg{{Signature: "s"}, {Signature: "s"}, {Signature: "a{sv}"}}, Out: []dbus.Arg{{Signature: "o"}},
			Handler: func(m *dbus.Message) ([]any, error) {
				return []any{dbus.ObjectPath("/req/one")}, nil
			}}}})
	srv.Export("/req/one", dbus.Interface{Name: "org.freedesktop.portal.Request",
		Methods: []dbus.Method{{Name: "Close", Handler: func(*dbus.Message) ([]any, error) { closed <- struct{}{}; return nil, nil }}}})
	srv.RequestName(ctx5(t), "org.freedesktop.portal.Desktop", 0)
	srv.RequestName(ctx5(t), portalBackendName, 0)
	d, _ := shell.Open(ctx5(t), shell.WithBusAddress(addr))
	defer d.Close()
	// When the caller gives up, not a limit on what is checked: long enough for
	// the portal to have answered with its own handle on a busy machine.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, err := d.OpenFile(ctx, shell.FileDialog{CurrentFilter: -1})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
	select {
	case <-closed:
	case <-time.After(3 * time.Second):
		t.Fatal("the pending request was not closed at the portal")
	}
}

func TestCancelBeforeThePortalAnswersClosesTheRequest(t *testing.T) {
	addr := startBus(t)
	srv := dial(t, addr)
	ctx, cancel := context.WithCancel(ctx5(t))
	defer cancel()
	closed, returned := make(chan struct{}, 1), make(chan struct{})
	err := srv.Export("/org/freedesktop/portal/desktop", dbus.Interface{
		Name: "org.freedesktop.portal.FileChooser",
		Methods: []dbus.Method{{Name: "OpenFile", In: []dbus.Arg{{Signature: "s"}, {Signature: "s"}, {Signature: "a{sv}"}}, Out: []dbus.Arg{{Signature: "o"}},
			Handler: func(m *dbus.Message) ([]any, error) {
				var parent, title string
				var opts map[string]dbus.Variant
				m.Store(&parent, &title, &opts)
				tok, _ := opts["handle_token"].Value.(string)
				path := dbus.ObjectPath("/org/freedesktop/portal/desktop/request/" + replaceDots(m.Sender[1:]) + "/" + tok)
				srv.Export(path, dbus.Interface{Name: "org.freedesktop.portal.Request",
					Methods: []dbus.Method{{Name: "Close", Handler: func(*dbus.Message) ([]any, error) { closed <- struct{}{}; return nil, nil }}}})
				cancel()
				<-returned // no answer while the caller is still there
				return []any{path}, nil
			}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	srv.RequestName(ctx5(t), "org.freedesktop.portal.Desktop", 0)
	srv.RequestName(ctx5(t), portalBackendName, 0)
	d, _ := shell.Open(ctx5(t), shell.WithBusAddress(addr))
	defer d.Close()
	_, err = d.OpenFile(ctx, shell.FileDialog{CurrentFilter: -1})
	close(returned)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	select {
	case <-closed:
	case <-time.After(10 * time.Second):
		t.Fatal("the pending request was not closed at the portal")
	}
}

func TestOpenURLNeedsPortal(t *testing.T) {
	d, _ := shell.Open(ctx5(t), shell.WithBusAddress(startBus(t)))
	defer d.Close()
	if err := d.OpenURL(ctx5(t), "ftp://example.org/f"); !errors.Is(err, shell.ErrInvalidURL) {
		t.Fatalf("ftp: %v", err)
	}
	if err := d.OpenURL(ctx5(t), "https://example.org/"); !errors.Is(err, shell.ErrUnavailable) {
		t.Fatalf("no portal: %v", err)
	}
}

func TestAutostart(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("desktop entries are the Linux form; elsewhere this would write to the user's own start-up list")
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	// On Windows the entry is in the user's registry, which outlives a test
	// that failed half way.
	remove := func() {
		if err := shell.DisableAutostart("org.example.App"); err != nil {
			t.Error(err)
		}
	}
	remove()
	t.Cleanup(remove)
	if on, _ := shell.AutostartEnabled("org.example.App"); on {
		t.Fatal("enabled before it was written")
	}
	if err := shell.EnableAutostart(shell.Autostart{ID: "org.example.App", Name: "App\nX-Evil=1", Exec: "/usr/bin/app --tray"}); err != nil {
		t.Fatal(err)
	}
	// Windows keeps autostart in the user's Run registry key, not in an XDG
	// desktop entry, so the entry text is checked where the file exists.
	if runtime.GOOS != "windows" {
		b, err := os.ReadFile(filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "autostart", "org.example.App.desktop"))
		if err != nil {
			t.Fatal(err)
		}
		if want := "Name=App X-Evil=1\nExec=/usr/bin/app --tray\n"; !contains(string(b), want) {
			t.Fatalf("entry:\n%s", b)
		}
	}
	if state, _ := shell.AutostartState("org.example.App"); state != shell.AutostartOn {
		t.Fatal("not enabled")
	}
	if err := shell.DisableAutostart("org.example.App"); err != nil {
		t.Fatal(err)
	}
	if err := shell.DisableAutostart("org.example.App"); err != nil {
		t.Fatal("disabling twice failed")
	}
	if err := shell.EnableAutostart(shell.Autostart{ID: "../x", Exec: "x"}); !errors.Is(err, shell.ErrInvalidID) {
		t.Fatalf("path in id: %v", err)
	}
}

// A GlobalShortcuts portal stand-in: CreateSession and BindShortcuts answer
// through Request.Response, and the test plays the user pressing the key.
func TestShortcutSession(t *testing.T) {
	addr := startBus(t)
	srv := dial(t, addr)
	reply := func(m *dbus.Message, opts map[string]dbus.Variant, results map[string]dbus.Variant) []any {
		tok, _ := opts["handle_token"].Value.(string)
		path := dbus.ObjectPath("/org/freedesktop/portal/desktop/request/" + replaceDots(m.Sender[1:]) + "/" + tok)
		go srv.EmitSignal(context.Background(), path, "org.freedesktop.portal.Request", "Response", uint32(0), results)
		return []any{path}
	}
	bound := make(chan []string, 1)
	srv.Export("/org/freedesktop/portal/desktop", dbus.Interface{
		Name: "org.freedesktop.portal.GlobalShortcuts",
		Methods: []dbus.Method{
			{Name: "CreateSession", In: []dbus.Arg{{Signature: "a{sv}"}}, Out: []dbus.Arg{{Signature: "o"}}, Handler: func(m *dbus.Message) ([]any, error) {
				var opts map[string]dbus.Variant
				m.Store(&opts)
				return reply(m, opts, map[string]dbus.Variant{"session_handle": {Sig: "s", Value: "/org/freedesktop/portal/desktop/session/test/s1"}}), nil
			}},
			{Name: "BindShortcuts", In: []dbus.Arg{{Signature: "o"}, {Signature: "a(sa{sv})"}, {Signature: "s"}, {Signature: "a{sv}"}}, Out: []dbus.Arg{{Signature: "o"}},
				Handler: func(m *dbus.Message) ([]any, error) {
					var session dbus.ObjectPath
					var list []struct {
						ID    string
						Props map[string]dbus.Variant
					}
					var parent string
					var opts map[string]dbus.Variant
					if err := m.Store(&session, &list, &parent, &opts); err != nil {
						return nil, err
					}
					var ids []string
					specs := []dbus.Struct{}
					for _, s := range list {
						ids = append(ids, s.ID+"="+variantOf(s.Props["preferred_trigger"]))
						specs = append(specs, dbus.Struct{s.ID, map[string]dbus.Variant{"trigger_description": {Sig: "s", Value: "bound " + variantOf(s.Props["preferred_trigger"])}}})
					}
					bound <- ids
					return reply(m, opts, map[string]dbus.Variant{"shortcuts": {Sig: "a(sa{sv})", Value: specs}}), nil
				}},
		},
	})
	srv.Export("/org/freedesktop/portal/desktop/session/test/s1", dbus.Interface{Name: "org.freedesktop.portal.Session",
		Methods: []dbus.Method{{Name: "Close", Handler: func(*dbus.Message) ([]any, error) { return nil, nil }}}})
	srv.RequestName(ctx5(t), "org.freedesktop.portal.Desktop", 0)
	srv.RequestName(ctx5(t), portalBackendName, 0)

	d, _ := shell.Open(ctx5(t), shell.WithBusAddress(addr))
	defer d.Close()
	sess, err := d.NewShortcutSession(ctx5(t))
	if err != nil {
		t.Fatal(err)
	}
	if sess.Handle() != "/org/freedesktop/portal/desktop/session/test/s1" {
		t.Fatalf("handle %q", sess.Handle())
	}
	got, err := sess.Bind(ctx5(t), []shell.Shortcut{{ID: "k1", Description: "d", Trigger: "CTRL+ALT+k"}})
	if err != nil || len(got) != 1 || got[0].ID != "k1" || got[0].Trigger != "bound CTRL+ALT+k" {
		t.Fatalf("Bind = %+v, %v", got, err)
	}
	if ids := <-bound; len(ids) != 1 || ids[0] != "k1=CTRL+ALT+k" {
		t.Fatalf("portal saw %v", ids)
	}
	srv.EmitSignal(ctx5(t), "/org/freedesktop/portal/desktop", "org.freedesktop.portal.GlobalShortcuts", "Activated", dbus.ObjectPath(sess.Handle()), "k1", uint64(5), map[string]dbus.Variant{})
	srv.EmitSignal(ctx5(t), "/org/freedesktop/portal/desktop", "org.freedesktop.portal.GlobalShortcuts", "Deactivated", dbus.ObjectPath(sess.Handle()), "k1", uint64(6), map[string]dbus.Variant{})
	if e := recv(t, sess.Events()); e.ID != "k1" || !e.Pressed || e.Timestamp != 5 {
		t.Fatalf("press %+v", e)
	}
	if e := recv(t, sess.Events()); e.Pressed {
		t.Fatalf("release %+v", e)
	}
	sess.Close()
	if _, ok := <-sess.Events(); ok {
		t.Fatal("events not closed")
	}
}

// The portal forwards a notification's action as ActionInvoked(id, action, parameter).
func TestPortalNotificationAction(t *testing.T) {
	addr := startBus(t)
	srv := dial(t, addr)
	added := make(chan string, 4)
	srv.Export("/org/freedesktop/portal/desktop", dbus.Interface{Name: "org.freedesktop.portal.Notification",
		Properties: []dbus.Property{{Name: "version", Signature: "u", Get: func() (any, error) { return uint32(1), nil }}},
		Methods: []dbus.Method{
			{Name: "AddNotification", In: []dbus.Arg{{Signature: "s"}, {Signature: "a{sv}"}}, Handler: func(m *dbus.Message) ([]any, error) {
				var id string
				var n map[string]dbus.Variant
				m.Store(&id, &n)
				added <- id + "|" + variantOf(n["title"]) + "|" + variantOf(n["priority"])
				return nil, nil
			}},
			{Name: "RemoveNotification", In: []dbus.Arg{{Signature: "s"}}, Handler: func(m *dbus.Message) ([]any, error) {
				var id string
				m.Store(&id)
				added <- "removed " + id
				return nil, nil
			}},
		}})
	srv.RequestName(ctx5(t), "org.freedesktop.portal.Desktop", 0)
	srv.RequestName(ctx5(t), portalBackendName, 0)
	d, _ := shell.Open(ctx5(t), shell.WithBusAddress(addr))
	defer d.Close()
	if b, err := d.NotificationBackend(ctx5(t)); err != nil || b != shell.BackendPortal {
		t.Fatalf("backend %v %v", b, err)
	}
	evs := d.NotificationEvents()
	if err := d.Notify(ctx5(t), shell.Notification{ID: "n1", Title: "Hi", Urgency: shell.UrgencyHigh, Icon: "dialog-information",
		Actions: []shell.NotificationAction{{ID: "yes", Label: "Yes"}}, DefaultAction: "open"}); err != nil {
		t.Fatal(err)
	}
	if got := <-added; got != "n1|Hi|high" {
		t.Fatalf("portal saw %q", got)
	}
	srv.EmitSignal(ctx5(t), "/org/freedesktop/portal/desktop", "org.freedesktop.portal.Notification", "ActionInvoked", "n1", "yes", []dbus.Variant{})
	if e := recv(t, evs); e.ID != "n1" || e.Action != "yes" {
		t.Fatalf("event %+v", e)
	}
	d.CloseNotification(ctx5(t), "n1")
	if got := <-added; got != "removed n1" {
		t.Fatalf("got %q", got)
	}
}

// A dialog that names no parent takes the one WithParent gives; one that names
// a parent keeps it.
func TestFileDialogDefaultParent(t *testing.T) {
	addr := startBus(t)
	srv := dial(t, addr)
	parents := make(chan string, 2)
	err := srv.Export("/org/freedesktop/portal/desktop", dbus.Interface{
		Name: "org.freedesktop.portal.FileChooser",
		Methods: []dbus.Method{{Name: "OpenFile", In: []dbus.Arg{{Signature: "s"}, {Signature: "s"}, {Signature: "a{sv}"}}, Out: []dbus.Arg{{Signature: "o"}},
			Handler: func(m *dbus.Message) ([]any, error) {
				var parent, title string
				var opts map[string]dbus.Variant
				m.Store(&parent, &title, &opts)
				parents <- parent
				tok, _ := opts["handle_token"].Value.(string)
				path := "/org/freedesktop/portal/desktop/request/" + replaceDots(m.Sender[1:]) + "/" + tok
				go srv.EmitSignal(context.Background(), dbus.ObjectPath(path), "org.freedesktop.portal.Request", "Response",
					uint32(1), map[string]dbus.Variant{})
				return []any{dbus.ObjectPath(path)}, nil
			}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	srv.RequestName(ctx5(t), "org.freedesktop.portal.Desktop", 0)
	srv.RequestName(ctx5(t), portalBackendName, 0)
	d, err := shell.Open(ctx5(t), shell.WithBusAddress(addr), shell.WithParent(shell.ParentFunc(func() string { return "wayland:main" })))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for _, c := range []struct{ given, want string }{{"", "wayland:main"}, {"x11:2a", "x11:2a"}} {
		// The answer is a cancelled dialog; only what was asked matters.
		dlg := shell.FileDialog{CurrentFilter: -1}
		if c.given != "" {
			dlg.Parent = shell.ParentFunc(func() string { return c.given })
		}
		_, _ = d.OpenFile(ctx5(t), dlg)
		if got := <-parents; got != c.want {
			t.Errorf("parent_window %q, want %q", got, c.want)
		}
	}
}

// portalBackendName makes a stand-in portal look as if it had a backend.
const portalBackendName = "org.freedesktop.impl.portal.desktop.test"
