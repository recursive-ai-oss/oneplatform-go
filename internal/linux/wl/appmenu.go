//go:build linux

package wl

// HasAppMenu reports whether the window can tell the compositor where its menu
// bar is served (KWin's org_kde_kwin_appmenu).
func (w *Window) HasAppMenu() bool { return w.top != nil && w.d.appmenu != nil }

// SetAppMenu names the com.canonical.dbusmenu object that is the window's menu
// bar; an empty service takes it back.
func (w *Window) SetAppMenu(service, path string) {
	if !w.HasAppMenu() {
		return
	}
	if service == "" {
		if w.appmenu != nil {
			w.appmenu.Release()
			w.appmenu = nil
		}
		return
	}
	if w.appmenu == nil {
		w.appmenu = w.d.appmenu.Create(w.surf)
	}
	w.appmenu.SetAddress(clip(service), clip(path))
}
