package shell

// Parent is the window a dialog belongs to. A *oneplatform.Window is one. It
// is asked for its handle when the dialog is shown, on the goroutine that
// shows it, so a window whose handle arrives late (Wayland) still parents it.
type Parent interface {
	// PortalParent returns "x11:" and the window id, "wayland:" and the
	// xdg-foreign handle, "win32:" or "cocoa:" and the window's handle, or ""
	// for no parent.
	PortalParent() string
}

// ParentFunc is a [Parent] for a window this library did not make, or one
// chosen at the time of the dialog.
type ParentFunc func() string

// PortalParent calls f.
func (f ParentFunc) PortalParent() string { return f() }

func parentString(p Parent) string {
	if p == nil {
		return ""
	}
	return p.PortalParent()
}

// orDefault is p, or the parent [WithParent] named.
func (d *Desktop) orDefault(p Parent) Parent {
	if p == nil {
		return d.parent
	}
	return p
}
