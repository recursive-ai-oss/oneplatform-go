//go:build linux

// Package wlbackend is oneplatform's Wayland window-system backend. It
// registers itself for backend.Wayland and implements the backend seam on
// top of package wl.
package wlbackend

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"time"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/internal/linux/wl"
	"recursiveai.org/go/oneplatform/placement"
	"recursiveai.org/go/oneplatform/wayland"
)

func init() { backend.Register(backend.Wayland, open) }

type wlBackend struct {
	d       *wl.Display
	sink    func(event.Event)
	cfg     backend.Config
	windows map[int]*wlWindow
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
	b := &wlBackend{d: d, sink: cfg.Sink, cfg: cfg, windows: map[int]*wlWindow{}}
	b.kw.b = b
	if s := d.Seat(); s != nil {
		b.clip = &clipboard{b: b}
	}
	return b, nil
}

func (b *wlBackend) Kind() backend.Kind { return backend.Wayland }

func (b *wlBackend) Pump(ctx context.Context, timeout time.Duration) error {
	switch {
	case timeout < 0:
		// Poll: a context that is already about to end reads what is queued.
		c, cancel := context.WithTimeout(ctx, time.Millisecond)
		defer cancel()
		return b.step(ctx, c)
	case timeout > 0:
		c, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		return b.step(ctx, c)
	}
	return b.step(ctx, ctx)
}

func (b *wlBackend) step(parent, c context.Context) error {
	err := b.d.Step(c)
	if err != nil && parent.Err() == nil && errors.Is(err, context.DeadlineExceeded) {
		return nil
	}
	return err
}

func (b *wlBackend) Wake() { b.d.Wake() }

func (b *wlBackend) WorkAreas() []placement.Rect {
	var out []placement.Rect
	for _, o := range b.d.Outputs() {
		if o.Width > 0 && o.Height > 0 {
			s := max(o.Scale, 1)
			out = append(out, placement.Rect{X: o.X, Y: o.Y, Width: o.Width / s, Height: o.Height / s})
		}
	}
	return out
}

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
	if !spec.Logical {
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
	b.windows[spec.ID] = w
	return w, nil
}

func (w *wlWindow) newToplevel(spec backend.WindowSpec, lw, lh int) error {
	cfg := wl.Config{
		Title: spec.Title, AppID: spec.AppID, Width: lw, Height: lh,
		MinWidth: spec.MinW, MinHeight: spec.MinH, MaxWidth: spec.MaxW, MaxHeight: spec.MaxH,
		NoResize:   !spec.Resizable,
		Borderless: spec.Decorations != backend.DecorAuto,
		Fullscreen: spec.Fullscreen,
	}
	if p := spec.Placement; p != nil {
		if p.Width > 0 && p.Height > 0 {
			cfg.Width, cfg.Height = p.Width, p.Height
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
	if !w.b.d.Has("zwlr_layer_shell_v1") {
		if o.Fallback {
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
	win, err := w.b.d.NewLayer(wl.LayerConfig{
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

func (c *clipboard) sel(n int) *wl.Selection {
	s := c.b.d.Seat()
	if s == nil {
		return nil
	}
	if n == 1 {
		return s.Primary()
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

func (c *clipboard) GetText(n int) (string, error) {
	s := c.sel(n)
	if s == nil {
		return "", backend.ErrUnsupported
	}
	for _, m := range textTypes {
		if !slices.Contains(s.Offered(), m) {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		b, err := s.ReadNow(ctx, m, 64<<20)
		cancel()
		return string(b), err
	}
	return "", nil
}

func (c *clipboard) Offered(n int) ([]string, error) {
	s := c.sel(n)
	if s == nil {
		return nil, backend.ErrUnsupported
	}
	return s.Offered(), nil
}
