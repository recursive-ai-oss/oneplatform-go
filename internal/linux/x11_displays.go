//go:build linux

package linux

import (
	"context"
	"errors"
	"slices"
	"strconv"

	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/internal/x11"
	"recursiveai.org/go/oneplatform/placement"
)

// Displays lists the RandR monitors, the primary first; without RandR 1.5 the
// whole screen is one display.
func (b *x11Backend) Displays() []backend.Display {
	screen := b.screenRect()
	work, ok := b.workArea()
	if !ok {
		work = screen
	}
	var out []backend.Display
	if b.randr != nil {
		ms, err := b.randr.GetMonitors(context.Background(), b.root, true)
		if err == nil {
			for _, m := range ms {
				r := placement.Rect{X: int(m.X), Y: int(m.Y), Width: int(m.Width), Height: int(m.Height)}
				name, _ := b.c.GetAtomName(context.Background(), m.Name)
				d := backend.Display{Name: name, Bounds: r, WorkArea: r.Intersect(work), Scale: b.scale, Primary: m.Primary}
				if d.Primary {
					out = slices.Insert(out, 0, d)
				} else {
					out = append(out, d)
				}
			}
		}
	}
	if len(out) == 0 {
		out = []backend.Display{{Bounds: screen, WorkArea: work, Scale: b.scale}}
	}
	if !out[0].Primary {
		out[0].Primary = true
	}
	backend.NameDisplays(out)
	return out
}

// SetVisible unmaps or maps the window (ICCCM 4.1.4).
func (w *x11Win) SetVisible(on bool) error {
	if on {
		_ = w.b.c.MapWindow(w.xid)
	} else {
		_ = w.b.c.UnmapWindow(w.xid)
	}
	w.hidden, w.mapped = !on, on
	w.b.flush()
	return nil
}

// argbVisual finds the 32-bit TrueColor visual a transparent window needs, and
// checks that a compositing manager is there to blend it (EWMH, _NET_WM_CM_Sn).
func (b *x11Backend) argbVisual() (x11.VisualID, error) {
	for n, s := range b.c.Setup().Screens {
		if s.Root != b.root {
			continue
		}
		owner, err := b.c.GetSelectionOwner(context.Background(), b.atom("_NET_WM_CM_S"+strconv.Itoa(n)))
		if err != nil || owner == 0 {
			return 0, errors.New("x11: a transparent window needs a compositing manager")
		}
		for _, d := range s.Depths {
			for _, v := range d.Visuals {
				if d.Depth == 32 && v.Class == 4 {
					return v.ID, nil
				}
			}
		}
	}
	return 0, errors.New("x11: the server has no 32-bit visual for a transparent window")
}

// depth is the depth of the window's pixels.
func (w *x11Win) depth() uint8 {
	if w.spec.Transparent {
		return 32
	}
	return 24
}
