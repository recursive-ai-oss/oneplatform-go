// Package portalreq makes calls to the XDG desktop portal that answer through
// a Request object: the call returns a handle at once and the result comes
// later as a Response signal, possibly after the user answered a dialog.
package portalreq

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"recursiveai.org/go/oneplatform/dbus"
)

const (
	Dest = "org.freedesktop.portal.Desktop"
	Path = dbus.ObjectPath("/org/freedesktop/portal/desktop")
)

// Response is the outcome of a portal request.
type Response struct {
	// Code is 0 for success, 1 when the user cancelled or declined, 2 for
	// any other end.
	Code uint32
	// Results are the request's result entries.
	Results map[string]dbus.Variant
}

var seq atomic.Uint64

// Token returns a fresh handle token.
func Token(prefix string) string { return fmt.Sprintf("%s%d", prefix, seq.Add(1)) }

// Do calls iface.member on the portal with args then an options dictionary,
// and waits for the Response. opts gets a handle_token. When ctx ends first
// the request is closed.
func Do(ctx context.Context, c *dbus.Conn, iface, member string, args []any, opts map[string]dbus.Variant) (Response, error) {
	if opts == nil {
		opts = map[string]dbus.Variant{}
	}
	token := Token("oneplatform_")
	tv, _ := dbus.MakeVariant(token)
	opts["handle_token"] = tv
	sender := strings.ReplaceAll(strings.TrimPrefix(c.UniqueName(), ":"), ".", "_")
	expect := dbus.ObjectPath("/org/freedesktop/portal/desktop/request/" + sender + "/" + token)
	done := make(chan Response, 1)
	sub, err := c.Subscribe(ctx, dbus.MatchRule{Interface: "org.freedesktop.portal.Request", Member: "Response", Path: expect}, func(m *dbus.Message) {
		var code uint32
		var results map[string]dbus.Variant
		if m.Store(&code, &results) != nil {
			code = 2
		}
		select {
		case done <- Response{Code: code, Results: results}:
		default:
		}
	})
	if err != nil {
		return Response{}, err
	}
	defer sub.Close(context.WithoutCancel(ctx))
	if NoBackend(ctx, c, iface) {
		return Response{}, &dbus.Error{Name: dbus.ErrorNameServiceUnknown, Text: iface + " needs " + MissingBackend}
	}
	body := append(append([]any{}, args...), opts)
	// The portal answers with the request's handle at once, however long the
	// user then takes; one that does not is not there.
	ack, cancelAck := context.WithTimeout(ctx, 10*time.Second)
	defer cancelAck()
	// Closing a request dismisses its dialog. Sent behind the call on the same
	// connection, it finds the request also when the handle is not yet known.
	dismiss := func(handle dbus.ObjectPath) {
		cl, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		_, _ = c.Call(cl, dbus.NewMethodCall(Dest, handle, "org.freedesktop.portal.Request", "Close"))
	}
	reply, err := c.Call(ack, dbus.NewMethodCall(Dest, Path, iface, member, body...))
	if err != nil {
		if ack.Err() != nil {
			dismiss(expect)
		}
		if ctx.Err() == nil && ack.Err() != nil {
			return Response{}, &dbus.Error{Name: dbus.ErrorNameServiceUnknown, Text: "the portal did not answer " + iface}
		}
		return Response{}, err
	}
	var handle dbus.ObjectPath
	if reply.Store(&handle) == nil && handle != expect && handle != "" {
		// An older portal picks its own handle: listen there too.
		sub2, err := c.Subscribe(ctx, dbus.MatchRule{Interface: "org.freedesktop.portal.Request", Member: "Response", Path: handle}, func(m *dbus.Message) {
			var code uint32
			var results map[string]dbus.Variant
			if m.Store(&code, &results) != nil {
				code = 2
			}
			select {
			case done <- Response{Code: code, Results: results}:
			default:
			}
		})
		if err == nil {
			defer sub2.Close(context.WithoutCancel(ctx))
		}
	}
	select {
	case r := <-done:
		return r, nil
	case <-ctx.Done():
		if handle != "" {
			dismiss(handle)
		}
		return Response{}, ctx.Err()
	case <-c.Done():
		return Response{}, c.Err()
	}
}
