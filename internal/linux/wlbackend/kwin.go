//go:build linux

package wlbackend

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"time"

	"recursiveai.org/go/oneplatform/dbus"
	"recursiveai.org/go/oneplatform/internal/backend"
)

// Keep-above on KWin.
//
// xdg-shell has no request to keep a window above others, so on KWin alone
// the backend uses KWin's scripting interface: a one-shot script, loaded only
// when the application asks, that sets or clears Window.keepAbove on the
// windows whose desktop file name or resource class is the application's own
// id. It never matches by title or size and never touches geometry, placement
// or focus. The script reports through a D-Bus method of this process, then
// it is unloaded and its file deleted before the call returns, so nothing
// stays loaded in the compositor. Other compositors get a typed error.

const (
	kwinName    = "org.kde.KWin"
	reportPath  = "/org/recursiveai/oneplatform/KeepAbove"
	reportIface = "org.recursiveai.oneplatform.KeepAbove"
	reportWait  = 3 * time.Second
)

var scriptSeq atomic.Uint64

// kwin lazily holds the session-bus connection used for the scripting calls.
type kwin struct {
	b       *wlBackend
	conn    *dbus.Conn
	checked bool
	present bool
	reports chan reportMsg
}

type reportMsg struct {
	token string
	n     int32
}

func (k *kwin) bus(ctx context.Context) (*dbus.Conn, error) {
	if k.conn != nil {
		return k.conn, nil
	}
	addr := ""
	if k.b.cfg.Getenv != nil {
		addr = k.b.cfg.Getenv("DBUS_SESSION_BUS_ADDRESS")
	}
	var c *dbus.Conn
	var err error
	if addr != "" {
		c, err = dbus.Dial(ctx, addr)
	} else {
		c, err = dbus.DialSession(ctx)
	}
	if err != nil {
		return nil, err
	}
	k.reports = make(chan reportMsg, 8)
	err = c.Export(reportPath, dbus.Interface{Name: reportIface, Methods: []dbus.Method{{
		Name: "Report",
		In:   []dbus.Arg{{Name: "token", Signature: "s"}, {Name: "count", Signature: "i"}},
		Handler: func(m *dbus.Message) ([]any, error) {
			var r reportMsg
			if err := m.Store(&r.token, &r.n); err != nil {
				return nil, err
			}
			select {
			case k.reports <- r:
			default:
			}
			return nil, nil
		},
	}}})
	if err != nil {
		c.Close()
		return nil, err
	}
	k.conn = c
	return c, nil
}

// available reports whether the session has KWin's scripting service.
func (k *kwin) available() bool {
	if k.checked {
		return k.present
	}
	k.checked = true
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	c, err := k.bus(ctx)
	if err != nil {
		return false
	}
	ok, err := c.NameHasOwner(ctx, kwinName)
	k.present = err == nil && ok
	return k.present
}

func (k *kwin) close() {
	if k.conn != nil {
		k.conn.Close()
		k.conn = nil
	}
}

func keepAboveScript(appID string, on bool, self, token string) string {
	// strconv.Quote yields a Go string literal, which is also a valid
	// JavaScript literal for the characters it escapes with \x, \u and \U
	// only when they fit; application ids are ASCII in practice, so refuse
	// anything else at the call site.
	return `(function () {
  var id = ` + strconv.Quote(appID) + `;
  var list = workspace.windowList ? workspace.windowList() : workspace.clientList();
  var n = 0;
  for (var i = 0; i < list.length; i++) {
    var w = list[i];
    if (w.desktopFileName === id || w.resourceClass === id) { w.keepAbove = ` + strconv.FormatBool(on) + `; n++; }
  }
  callDBus(` + strconv.Quote(self) + `, "` + reportPath + `", "` + reportIface + `", "Report", ` + strconv.Quote(token) + `, n);
})();
`
}

func asciiID(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7e {
			return false
		}
	}
	return len(s) > 0 && len(s) <= 255
}

// set runs the one-shot script for appID.
func (k *kwin) set(appID string, on bool) error {
	unavailable := func(msg string) error {
		return &backend.KeepAboveUnavailableError{Message: msg, Requirement: "KWin's scripting interface (org.kde.KWin /Scripting)"}
	}
	if !k.available() {
		return unavailable("this Wayland compositor has no protocol for keeping a window above others")
	}
	if !asciiID(appID) {
		return unavailable("keep-above on KWin needs an ASCII application id")
	}
	ctx, cancel := context.WithTimeout(context.Background(), reportWait+2*time.Second)
	defer cancel()
	c, err := k.bus(ctx)
	if err != nil {
		return unavailable("cannot reach the session bus: " + err.Error())
	}
	dir := ""
	if k.b.cfg.Getenv != nil {
		dir = k.b.cfg.Getenv("XDG_RUNTIME_DIR")
	}
	if dir == "" {
		dir = os.TempDir()
	}
	n := scriptSeq.Add(1)
	name := fmt.Sprintf("oneplatform-keepabove-%d-%d", os.Getpid(), n)
	path := filepath.Join(dir, name+".js")
	if err := os.WriteFile(path, []byte(keepAboveScript(appID, on, c.UniqueName(), name)), 0o600); err != nil {
		return err
	}
	defer os.Remove(path)

	scripting := c.Object(kwinName, "/Scripting")
	reply, err := scripting.Call(ctx, "org.kde.kwin.Scripting.loadScript", path, name)
	if err != nil {
		return unavailable("KWin refused the script: " + err.Error())
	}
	var id int32
	if err := reply.Store(&id); err != nil || id < 0 {
		return unavailable("KWin did not load the script")
	}
	defer func() {
		uctx, ucancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer ucancel()
		_, _ = scripting.Call(uctx, "org.kde.kwin.Scripting.unloadScript", name)
	}()
	// The script object is at /Scripting/Script<id> in KWin 6 and /<id> before.
	var runErr error
	for _, p := range []dbus.ObjectPath{dbus.ObjectPath("/Scripting/Script" + strconv.Itoa(int(id))), dbus.ObjectPath("/" + strconv.Itoa(int(id)))} {
		if _, runErr = c.Object(kwinName, p).Call(ctx, "org.kde.kwin.Script.run"); runErr == nil {
			break
		}
	}
	if runErr != nil {
		return unavailable("KWin could not run the script: " + runErr.Error())
	}
	timer := time.NewTimer(reportWait)
	defer timer.Stop()
	for {
		select {
		case r := <-k.reports:
			if r.token != name {
				continue // a late report of an earlier call
			}
			if r.n == 0 {
				return unavailable("KWin has no window with the application id " + strconv.Quote(appID))
			}
			return nil
		case <-timer.C:
			return unavailable("the KWin script did not report within " + reportWait.String())
		}
	}
}
