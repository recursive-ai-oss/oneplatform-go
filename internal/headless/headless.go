// Package headless is a backend with no screen: windows are values that keep
// their properties, nothing is drawn, and input arrives only from the
// injector. It makes the event model testable anywhere.
package headless

import (
	"bytes"
	"context"
	"image"
	"slices"
	"time"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/menu"
	"recursiveai.org/go/oneplatform/placement"
)

func init() {
	backend.Register(backend.Headless, func(c backend.Config) (backend.Backend, error) {
		return &be{cfg: c, wake: make(chan struct{}, 1)}, nil
	})
}

type be struct {
	cfg  backend.Config
	wake chan struct{}
	clip clip
}

func (b *be) Kind() backend.Kind { return backend.Headless }

func (b *be) Pump(ctx context.Context, timeout time.Duration) error {
	if timeout < 0 {
		return ctx.Err() // a Wake is for the next Pump that would block
	}
	var tc <-chan time.Time
	if timeout > 0 {
		t := time.NewTimer(timeout)
		defer t.Stop()
		tc = t.C
	}
	select {
	case <-b.wake:
	case <-tc:
	case <-ctx.Done():
		return ctx.Err()
	}
	return nil
}

func (b *be) Wake() {
	select {
	case b.wake <- struct{}{}:
	default:
	}
}

func (b *be) WorkAreas() []placement.Rect { return []placement.Rect{{Width: 1920, Height: 1080}} }
func (b *be) Displays() []backend.Display {
	r := placement.Rect{Width: 1920, Height: 1080}
	return []backend.Display{{Name: "headless", Bounds: r, WorkArea: r, Scale: 1, Primary: true}}
}
func (b *be) Clipboard() backend.Clipboard { return &b.clip }
func (b *be) Close() error                 { return nil }

func (b *be) NewWindow(s backend.WindowSpec) (backend.Window, error) {
	w, h := s.Width, s.Height
	st := backend.State{Title: s.Title, Width: w, Height: h, Scale: 1, DensityDPI: 96, Focused: true,
		Fullscreen: s.Fullscreen, CanPresentPixels: true, Decoration: backend.FrameClient, Transparent: s.Transparent}
	if s.Decorations == backend.DecorAuto {
		st.Decoration = backend.FrameServer
	}
	if s.Decorations == backend.DecorNone {
		st.Decoration = backend.FrameNone
	}
	if s.Role == backend.Overlay && s.Overlay != nil {
		st.ClickThrough = s.Overlay.ClickThrough
	}
	return &win{b: b, id: s.ID, st: st, popup: s.Role == backend.Popup}, nil
}

type win struct {
	b  *be
	id event.WindowID
	st backend.State

	popup bool
}

func (w *win) tgt() event.Target { return event.Target{Window: w.id} }

func (w *win) Close() error                        { w.st.Closed = true; return nil }
func (w *win) Snapshot() backend.State             { return w.st }
func (w *win) Native() backend.Handle              { return backend.Handle{Kind: backend.Headless} }
func (w *win) SetTitle(t string)                   { w.st.Title = t }
func (w *win) SetIcon([]backend.Icon, string) bool { return false }
func (w *win) Resize(width, height int) {
	w.st.Width, w.st.Height = width, height
	w.b.cfg.Sink(event.Resize{Target: w.tgt(), Width: width, Height: height})
}
func (w *win) SetSizeLimits(int, int, int, int) {}
func (w *win) MoveTo(x, y int) error            { return backend.ErrUnsupported }
func (w *win) SetVisible(on bool) error         { w.st.Hidden = !on; return nil }
func (w *win) Gestures() backend.Gestures {
	return backend.GesturePinch | backend.GestureSwipe | backend.GestureHold | backend.GestureSmartMagnify
}
func (w *win) CanSetAppMenu() bool       { return !w.popup }
func (w *win) SetAppMenu(string, string) {}
func (w *win) Maximize()                 { w.st.Maximized, w.st.Minimized = true, false }
func (w *win) Minimize()                 { w.st.Minimized = true }
func (w *win) Restore()                  { w.st.Maximized, w.st.Minimized, w.st.Fullscreen = false, false, false }
func (w *win) SetFullscreen(on bool)     { w.st.Fullscreen = on }
func (w *win) SetKeepAbove(bool) error {
	return &backend.KeepAboveUnavailableError{Message: "headless windows have no stacking", Requirement: "a window system"}
}
func (w *win) Activate(string) error         { return nil }
func (w *win) SetCursor(backend.Cursor)      {}
func (w *win) SetCursorHidden(h bool)        { w.st.CursorHidden = h }
func (w *win) SetCursorLocked(l bool)        { w.st.CursorLocked = l }
func (w *win) SetClickThrough(on bool) error { w.st.ClickThrough = on; return nil }
func (w *win) SetTextInput(t backend.TextInput) error {
	w.st.TextInputActive = t.Active
	return nil
}
func (w *win) ApplyPlacement(p placement.Window) {
	if p.Width > 0 && p.Height > 0 {
		w.st.Width, w.st.Height = p.Width, p.Height
	}
	w.st.Maximized = p.State == placement.Maximized
	w.st.Fullscreen = p.State == placement.Fullscreen
}
func (w *win) StartMove()              {}
func (w *win) StartResize(int)         {}
func (w *win) ShowWindowMenu(int, int) {}

func (w *win) ContextMenuSupported() bool { return w.b.cfg.HeadlessMenus }
func (w *win) ShowContextMenu([]menu.Item, float32, float32) error {
	return nil
}
func (w *win) EndContextMenu(id string) {
	if w.b.cfg.Sink != nil {
		w.b.cfg.Sink(event.ContextMenuClosed{Target: w.tgt(), ID: id})
	}
}
func (w *win) EditMenuSupported() bool            { return w.b.cfg.HeadlessMenus }
func (w *win) ShowEditMenu(image.Rectangle) error { return nil }
func (w *win) HideEditMenu()                      {}
func (w *win) Present(backend.Frame) error        { return nil }
func (w *win) PresentWouldBlock(bool) bool        { return false }

// clip is the run's private clipboard.
type clip struct{ items [2]map[string][]byte }

func (c *clip) Supports(int) bool { return true }
func (c *clip) SetText(sel int, t string) bool {
	c.items[sel&1] = nil
	if t != "" {
		c.items[sel&1] = map[string][]byte{backend.TextMIME: []byte(t)}
	}
	return true
}
func (c *clip) GetText(sel int) (string, error) { return string(c.items[sel&1][backend.TextMIME]), nil }
func (c *clip) Offered(sel int) ([]string, error) {
	var out []string
	for m := range c.items[sel&1] {
		out = append(out, m)
	}
	slices.Sort(out)
	return out, nil
}
func (c *clip) SetData(sel int, items map[string][]byte) bool {
	m := make(map[string][]byte, len(items))
	for k, v := range items {
		m[k] = bytes.Clone(v)
	}
	c.items[sel&1] = m
	return true
}
func (c *clip) GetData(sel int, mime string) ([]byte, error) {
	return bytes.Clone(c.items[sel&1][mime]), nil
}

// SetAcceptDrops lets injected drags reach the window; there is no other
// program to drag from.
func (w *win) SetAcceptDrops(bool) error { return nil }

// StartDrag keeps nothing: there is no other program to drag to, and a test
// ends the drag through the injector.
func (w *win) StartDrag(map[string][]byte, event.DragAction) error { return nil }

// CancelDrag does nothing.
func (w *win) CancelDrag() {}
