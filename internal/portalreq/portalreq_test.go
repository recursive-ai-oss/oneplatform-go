package portalreq_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/oneplatform/dbus"
	"recursiveai.org/go/oneplatform/internal/portalreq"
	"recursiveai.org/go/oneplatform/internal/testbus"
)

func TestCancelBeforeTheReplyClosesTheRequest(t *testing.T) {
	addr := testbus.Start(t)
	limit, done := context.WithTimeout(context.Background(), 20*time.Second)
	defer done()
	dial := func() *dbus.Conn {
		c, err := dbus.Dial(limit, addr)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
	srv, c := dial(), dial()
	ctx, cancel := context.WithCancel(limit)
	defer cancel()
	closed, returned := make(chan struct{}, 1), make(chan struct{})
	err := srv.Export(portalreq.Path, dbus.Interface{Name: "org.freedesktop.portal.Screenshot", Methods: []dbus.Method{{
		Name: "Screenshot", In: []dbus.Arg{{Signature: "s"}, {Signature: "a{sv}"}}, Out: []dbus.Arg{{Signature: "o"}},
		Handler: func(m *dbus.Message) ([]any, error) {
			var parent string
			var opts map[string]dbus.Variant
			if err := m.Store(&parent, &opts); err != nil {
				return nil, err
			}
			token, _ := opts["handle_token"].Value.(string)
			path := dbus.ObjectPath("/org/freedesktop/portal/desktop/request/" +
				strings.ReplaceAll(strings.TrimPrefix(m.Sender, ":"), ".", "_") + "/" + token)
			srv.Export(path, dbus.Interface{Name: "org.freedesktop.portal.Request", Methods: []dbus.Method{{
				Name: "Close", Handler: func(*dbus.Message) ([]any, error) { closed <- struct{}{}; return nil, nil }}}})
			cancel()
			<-returned // no answer while the caller is still there
			return []any{path}, nil
		}}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{portalreq.Dest, "org.freedesktop.impl.portal.desktop.test"} {
		if _, err := srv.RequestName(limit, name, 0); err != nil {
			t.Fatal(err)
		}
	}
	_, err = portalreq.Do(ctx, c, "org.freedesktop.portal.Screenshot", "Screenshot", []any{""}, nil)
	close(returned)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	select {
	case <-closed:
	case <-limit.Done():
		t.Fatal("the pending request was not closed at the portal")
	}
}
