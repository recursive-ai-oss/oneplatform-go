//go:build linux

// Package wlbackend is oneplatform's Wayland window-system backend. It
// registers itself for backend.Wayland and implements the backend seam on
// top of package wl.
package wlbackend

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"time"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/internal/linux/wl"
	"recursiveai.org/go/oneplatform/internal/wayland"
	"recursiveai.org/go/oneplatform/placement"
)

func init() { backend.Register(backend.Wayland, open) }

type wlBackend struct {
	d       *wl.Display
	sink    func(event.Event)
	cfg     backend.Config
	windows map[event.WindowID]*wlWindow
	clip    *clipboard
	kw      kwin
}

func open(cfg backend.Config) (backend.Backend, error) {
	name := cfg.DisplayName
	if name == "" && cfg.Getenv != nil {
		name = cfg.Getenv("WAYLAND_DISPLAY")
	}
	if name == "" {
		return nil, fmt.Errorf("%w: WAYLAND_DISPLAY is not set", backend.ErrNoDisplay)
	}
	opts := []wayland.Option{wayland.WithDisplay(name)}
	if !filepath.IsAbs(name) && cfg.Getenv != nil {
		if dir := cfg.Getenv("XDG_RUNTIME_DIR"); dir != "" {
			opts = append(opts, wayland.WithRuntimeDir(dir))
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	d, err := wl.Open(ctx, wl.WithConnectOptions(opts...))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", backend.ErrNoDisplay, err)
	}
	b := &wlBackend{d: d, sink: cfg.Sink, cfg: cfg, windows: map[event.WindowID]*wlWindow{}}
	b.kw.b = b
	d.ForeignV1 = cfg.Getenv("ONEPLATFORM_XDG_FOREIGN") == "1"
	d.OnOutputs(func() { b.emit(event.DisplaysChanged{}) })
	if s := d.Seat(); s != nil {
		b.clip = &clipboard{b: b}
	}
	return b, nil
}

func (b *wlBackend) Kind() backend.Kind { return backend.Wayland }

func (b *wlBackend) Pump(ctx context.Context, timeout time.Duration) error {
	switch {
	case timeout < 0:
		return b.d.Poll(ctx)
	case timeout > 0:
		c, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		return b.step(ctx, c)
	}
	return b.step(ctx, ctx)
}

func (b *wlBackend) step(parent, c context.Context) error {
	err := b.d.Step(c)
	if err != nil && parent.Err() == nil && b.d.Err() == nil &&
		(errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled)) {
		// The step's own timeout, or a wake that raced it: neither is a failure.
		return nil
	}
	return err
}

func (b *wlBackend) Wake() { b.d.Wake() }

// WorkAreas is empty: a Wayland client is never told where panels are, and
// outputs alone would claim areas panels cover.
func (b *wlBackend) WorkAreas() []placement.Rect { return nil }

func (b *wlBackend) Clipboard() backend.Clipboard {
	if b.clip == nil {
		return nil
	}
	return b.clip
}

func (b *wlBackend) Close() error {
	for _, w := range b.windows {
		w.win.Close()
	}
	b.windows = nil
	b.kw.close()
	return b.d.Close()
}

func (b *wlBackend) emit(e event.Event) {
	if b.sink != nil {
		b.sink(e)
	}
}

func (b *wlBackend) NewWindow(spec backend.WindowSpec) (backend.Window, error) {
	w := &wlWindow{b: b, id: spec.ID, spec: spec}
	scale := 1
	if outs := b.d.Outputs(); len(outs) > 0 {
		scale = max(outs[0].Scale, 1)
	}
	lw, lh := spec.Width, spec.Height
	if spec.Pixels {
		lw, lh = (lw+scale-1)/scale, (lh+scale-1)/scale
	}
	var err error
	switch {
	case spec.Role == backend.Popup && spec.Popup != nil:
		err = w.newPopup(spec, lw, lh)
	case spec.Role == backend.Overlay && spec.Overlay != nil:
		err = w.newOverlay(spec, lw, lh)
	default:
		err = w.newToplevel(spec, lw, lh)
	}
	if err != nil {
		return nil, err
	}
	w.win.SetHandler(w.onEvent)
	if len(spec.Icons) > 0 {
		w.SetIcon(spec.Icons, "") // not every compositor takes window icons
	}
	b.windows[spec.ID] = w
	// The first configure says how large the window is, so wait for it: a
	// program may draw as soon as it has the window.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	for i := 0; i < 3 && !w.win.Configured(); i++ {
		if b.d.Roundtrip(ctx) != nil {
			break
		}
	}
	return w, nil
}

func (w *wlWindow) newToplevel(spec backend.WindowSpec, lw, lh int) error {
	cfg := wl.Config{
		Title: spec.Title, AppID: spec.AppID, Width: lw, Height: lh,
		MinWidth: spec.MinW, MinHeight: spec.MinH, MaxWidth: spec.MaxW, MaxHeight: spec.MaxH,
		NoResize:   !spec.Resizable,
		Borderless: spec.Decorations == backend.DecorNone,
		// "Client" means the library draws the frame.
		ClientFrame: spec.Decorations == backend.DecorClient,
		Fullscreen:  spec.Fullscreen,
	}
	if spec.Pixels {
		cfg.PixelWidth, cfg.PixelHeight = spec.Width, spec.Height
	}
	if p := spec.Placement; p != nil {
		if p.Width > 0 && p.Height > 0 {
			cfg.Width, cfg.Height = p.Width, p.Height
			cfg.PixelWidth, cfg.PixelHeight = 0, 0 // a placement is logical here
		}
		cfg.Maximized = p.State == placement.Maximized
		cfg.Fullscreen = cfg.Fullscreen || p.State == placement.Fullscreen
	}
	if pw, ok := spec.Parent.(*wlWindow); ok && spec.Role == backend.Dialog {
		cfg.Parent = pw.win
	}
	win, err := w.b.d.NewToplevel(cfg)
	if err != nil {
		return err
	}
	w.win = win
	return nil
}

func (w *wlWindow) newPopup(spec backend.WindowSpec, lw, lh int) error {
	parent, ok := spec.Parent.(*wlWindow)
	if !ok {
		return errors.New("oneplatform: a popup needs a parent window")
	}
	ps := spec.Popup
	win, err := w.b.d.NewPopup(parent.win, placement.Popup{
		AnchorRect: ps.Anchor, Size: placement.Size{Width: lw, Height: lh},
		Anchor: ps.AnchorEdge, Gravity: ps.Gravity, Offset: ps.Offset, Adjust: ps.Adjust,
	}, ps.Grab)
	if err != nil {
		return err
	}
	w.win = win
	return nil
}

func (w *wlWindow) newOverlay(spec backend.WindowSpec, lw, lh int) error {
	o := spec.Overlay
	// wlr-layer-shell: a size of 0 along an axis anchored on both of its edges
	// stretches the surface across the output.
	if o.Anchors&12 == 12 {
		lw = 0
	}
	if o.Anchors&3 == 3 {
		lh = 0
	}
	if !w.b.d.Has("zwlr_layer_shell_v1") {
		if o.Fallback {
			w.fellBack = true
			return w.newToplevel(spec, lw, lh)
		}
		return &backend.OverlayUnavailableError{Message: "the compositor offers no wlr-layer-shell, so it cannot show overlay windows"}
	}
	layer := uint32(2) // top: below fullscreen windows
	if o.Layer == 1 {
		layer = 3 // overlay: above them
	}
	kb := uint32(0)
	switch o.Keyboard {
	case 1:
		kb = 2 // on demand
	case 2:
		kb = 1 // exclusive
	}
	var pw, ph int
	if spec.Pixels {
		if lw > 0 {
			pw = spec.Width
		}
		if lh > 0 {
			ph = spec.Height
		}
	}
	win, err := w.b.d.NewLayer(wl.LayerConfig{
		PixelWidth: pw, PixelHeight: ph,
		Namespace: o.Namespace, Layer: layer, Anchor: uint32(o.Anchors), Width: lw, Height: lh,
		Margin:        [4]int{o.MarginTop, o.MarginRight, o.MarginBottom, o.MarginLeft},
		ExclusiveZone: o.ExclusiveZone, Keyboard: kb, ClickThrough: o.ClickThrough,
	})
	if err != nil {
		return err
	}
	w.win = win
	w.clickThrough = o.ClickThrough
	return nil
}

// ---- clipboard ----

type clipboard struct{ b *wlBackend }

// sel returns the selection. The primary selection is not offered on Wayland:
// OnePlatform has it on X11 only, and compositors disagree on whether the
// middle-click paste exists at all.
func (c *clipboard) sel(n int) *wl.Selection {
	s := c.b.d.Seat()
	if s == nil || n != 0 {
		return nil
	}
	return s.Clipboard()
}

func (c *clipboard) Supports(n int) bool { return c.sel(n) != nil }

// textTypes are the MIME types text is offered under, preferred first.
var textTypes = []string{"text/plain;charset=utf-8", "text/plain", "UTF8_STRING", "TEXT", "STRING"}

func (c *clipboard) SetText(n int, text string) bool {
	s := c.sel(n)
	if s == nil {
		return false
	}
	data := map[string][]byte{}
	for _, m := range textTypes {
		data[m] = []byte(text)
	}
	return s.Set(data) == nil
}

// sync makes the compositor deliver what it has already sent about the
// selection, so a read sees a change another program just made.
func (c *clipboard) sync() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = c.b.d.Roundtrip(ctx)
}

// GetText returns the selection's text up to the first NUL, "" when it holds
// none (or the selection does not exist here).
func (c *clipboard) GetText(n int) (string, error) {
	s := c.sel(n)
	if s == nil {
		return "", nil
	}
	c.sync()
	for _, m := range textTypes {
		if !slices.Contains(s.Offered(), m) {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		b, err := s.ReadNow(ctx, m, 64<<20)
		cancel()
		if i := bytes.IndexByte(b, 0); i >= 0 {
			b = b[:i]
		}
		return string(b), err
	}
	return "", nil
}

func (c *clipboard) Offered(n int) ([]string, error) {
	s := c.sel(n)
	if s == nil {
		return nil, nil
	}
	c.sync()
	return s.Offered(), nil
}

// SetData offers each item under its MIME type, text under every name of it.
func (c *clipboard) SetData(n int, items map[string][]byte) bool {
	s := c.sel(n)
	if s == nil {
		return false
	}
	data := maps.Clone(items)
	if t, ok := items[backend.TextMIME]; ok {
		for _, m := range textTypes {
			data[m] = t
		}
	}
	return s.Set(data) == nil
}

// GetData reads one MIME type from the selection's owner.
func (c *clipboard) GetData(n int, mime string) ([]byte, error) {
	s := c.sel(n)
	if s == nil {
		return nil, nil
	}
	c.sync()
	if !slices.Contains(s.Offered(), mime) {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return s.ReadNow(ctx, mime, 64<<20)
}

// Displays lists the outputs. Wayland names no primary; the first is taken.
func (b *wlBackend) Displays() []backend.Display {
	var out []backend.Display
	for i, o := range b.d.Outputs() {
		s := max(o.Scale, 1)
		r := placement.Rect{X: o.X, Y: o.Y, Width: o.Width / s, Height: o.Height / s}
		out = append(out, backend.Display{Name: o.Name, Bounds: r, WorkArea: r, Scale: float32(s), Primary: i == 0})
	}
	backend.NameDisplays(out)
	return out
}
