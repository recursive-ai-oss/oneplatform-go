//go:build linux

package linux

import "recursiveai.org/go/oneplatform/internal/x11"

// CanSetAppMenu reports that the window can carry its menu bar's address.
func (w *x11Win) CanSetAppMenu() bool { return !w.overrideRedirect }

// SetAppMenu sets the properties KDE's global menu reads from a window.
func (w *x11Win) SetAppMenu(service, path string) {
	b := w.b
	for name, value := range map[string]string{"_KDE_NET_WM_APPMENU_SERVICE_NAME": service, "_KDE_NET_WM_APPMENU_OBJECT_PATH": path} {
		if service == "" {
			_ = b.c.DeleteProperty(w.xid, b.atom(name))
		} else {
			_ = b.c.SetPropertyString(w.xid, b.atom(name), x11.AtomString, value)
		}
	}
	b.flush()
}
