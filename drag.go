package oneplatform

import (
	"errors"
	"fmt"
	"image"
	"image/draw"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/internal/dragdrop"
)

// DragData is what a drag carries. Other programs see each part under its MIME
// type.
type DragData struct {
	// Files are absolute paths of files or folders, offered as file: URIs.
	// On Windows a rooted path without a drive is on the current one.
	Files []string
	// URLs are links, such as https://example.com/.
	URLs []string
	// Text is plain text; empty for none.
	Text string
	// HTML is an HTML fragment; empty for none.
	HTML string
	// Custom holds data in formats of the program's own, by MIME type, such
	// as application/x-notes-item. Only programs that know a type read it.
	Custom map[string][]byte

	// Image is the picture that follows the pointer, in physical pixels, and
	// HotSpot the point of it under the pointer. It is shown on Wayland and
	// macOS; X11, Windows and the headless backend show the cursor alone. A
	// picture over 1024 pixels a side is cut off there.
	Image   image.Image
	HotSpot image.Point
}

// Errors of starting a drag.
var (
	// ErrInvalidDrag means the data is empty, too large or malformed, or no
	// action is allowed.
	ErrInvalidDrag = errors.New("oneplatform: nothing that can be dragged")
	// ErrNoButtonHeld means no pointer button is down: a drag starts from the
	// press that began it.
	ErrNoButtonHeld = errors.New("oneplatform: a drag starts while a button is held")
	// ErrDragInProgress means a drag the program started has not ended.
	ErrDragInProgress = backend.ErrDragInProgress
)

const textUTF8 = "text/plain;charset=utf-8"

// formats is the data by MIME type, at most [dragdrop.MaxData] bytes in all.
func (d DragData) formats() (map[string][]byte, error) {
	out := map[string][]byte{}
	var list strings.Builder
	for _, p := range d.Files {
		// Windows takes a rooted path without a drive as one on the current
		// drive.
		if runtime.GOOS == "windows" && p != "" && os.IsPathSeparator(p[0]) {
			if full, err := filepath.Abs(p); err == nil {
				p = full
			}
		}
		if !filepath.IsAbs(p) || strings.ContainsRune(p, 0) {
			return nil, fmt.Errorf("%w: %q is not an absolute path", ErrInvalidDrag, p)
		}
		path := filepath.ToSlash(p)
		if !strings.HasPrefix(path, "/") {
			path = "/" + path
		}
		list.WriteString((&url.URL{Scheme: "file", Path: path}).String() + "\r\n")
	}
	for _, a := range d.URLs {
		if u, err := url.Parse(a); err != nil || u.Scheme == "" || strings.ContainsAny(a, "\r\n\x00") {
			return nil, fmt.Errorf("%w: %q is not a URL", ErrInvalidDrag, a)
		}
		list.WriteString(a + "\r\n")
	}
	if list.Len() > 0 {
		out[dragdrop.URIList] = []byte(list.String())
	}
	if d.Text != "" {
		out[textUTF8] = []byte(d.Text)
	}
	if d.HTML != "" {
		out[dragdrop.HTML] = []byte(d.HTML)
	}
	for m, b := range d.Custom {
		if !strings.Contains(m, "/") || len(m) > 255 || m == dragdrop.URIList || m == dragdrop.HTML || strings.HasPrefix(m, "text/plain") {
			return nil, fmt.Errorf("%w: %q is not a format of the program's own", ErrInvalidDrag, m)
		}
		out[m] = slices.Clone(b)
	}
	n := 0
	for _, b := range out {
		n += len(b)
	}
	if len(out) == 0 || len(out) > 64 || n > dragdrop.MaxData {
		return nil, ErrInvalidDrag
	}
	return out, nil
}

// maxDragPicture bounds each side of a drag picture.
const maxDragPicture = 1024

// picture is the drag picture as the backends take it: premultiplied, at the
// origin, and no larger than the bound. Both are zero with none.
func (d DragData) picture() (*image.RGBA, image.Point) {
	if d.Image == nil {
		return nil, image.Point{}
	}
	r := d.Image.Bounds()
	size := image.Pt(min(r.Dx(), maxDragPicture), min(r.Dy(), maxDragPicture))
	if size.X <= 0 || size.Y <= 0 {
		return nil, image.Point{}
	}
	out := image.NewRGBA(image.Rectangle{Max: size})
	draw.Draw(out, out.Rect, d.Image, r.Min, draw.Src)
	return out, image.Pt(min(max(d.HotSpot.X, 0), size.X), min(max(d.HotSpot.Y, 0), size.Y))
}

type startedDrag struct {
	data    map[string][]byte
	allowed event.DragAction
}

// CanStartDrag reports whether [Window.StartDrag] works here: Wayland, X11,
// Windows, macOS and the headless backend. It is false on a Wayland
// compositor without a data device manager of version 3.
func (w *Window) CanStartDrag() bool {
	_, ok := w.impl.(backend.DragStarter)
	if a, limited := w.impl.(backend.DragAvailability); limited {
		return a.CanStartDrag()
	}
	return ok
}

// CanAcceptDrops reports whether [Window.SetAcceptDrops] can turn drops on.
func (w *Window) CanAcceptDrops() bool {
	_, ok := w.impl.(backend.DropTarget)
	if a, limited := w.impl.(backend.DragAvailability); limited {
		return a.CanAcceptDrops()
	}
	return ok
}

// StartDrag starts dragging data out of the window while the user holds a
// pointer button down: call it on the pointer move that decided a drag began.
// The system then owns the pointer and shows its drag cursor until the user
// drops or presses Escape, and one [event.DragDone] says what happened. The
// data is copied.
//
// The error matches [ErrUnsupported] where this library cannot start drags,
// or [ErrInvalidDrag], [ErrNoButtonHeld], [ErrDragInProgress] or [ErrClosed].
func (w *Window) StartDrag(d DragData, allowed event.DragAction) error {
	if w.Closed() {
		return ErrClosed
	}
	s, ok := w.impl.(backend.DragStarter)
	if !ok || !w.CanStartDrag() {
		return ErrUnsupported
	}
	for _, x := range w.app.windows {
		if x.started != nil {
			return ErrDragInProgress
		}
	}
	data, err := d.formats()
	if err != nil {
		return err
	}
	if allowed&(event.DragCopy|event.DragMove|event.DragLink) == 0 {
		return fmt.Errorf("%w: no action is allowed", ErrInvalidDrag)
	}
	if len(w.app.input.buttons) == 0 || !slices.Contains(slices.Collect(maps.Values(w.app.input.buttons)), true) {
		return ErrNoButtonHeld
	}
	if p, ok := w.impl.(backend.DragPicturer); ok {
		p.SetDragPicture(d.picture())
	}
	if err := s.StartDrag(data, allowed); err != nil {
		return err
	}
	w.started = &startedDrag{data, allowed}
	return nil
}

// CancelDrag ends the drag the window started; its [event.DragDone] carries
// [event.DragNone]. It does nothing when there is none. On macOS the system
// cannot take a drag back: it runs on until the button is let go, and
// [ErrDragInProgress] meets a new one until then.
func (w *Window) CancelDrag() {
	if w.started == nil {
		return
	}
	if s, ok := w.impl.(backend.DragStarter); ok {
		s.CancelDrag()
	}
	// A backend that had nothing left to cancel posts no event.
	if w.started != nil {
		w.app.deliver(event.DragDone{Target: tgt(w)})
	}
}

// dragDone releases the buttons the system took with the drag, then posts the
// event.
func (a *App) dragDone(e event.DragDone) {
	for _, w := range a.windows {
		if w.id == e.Window {
			w.started = nil
		}
	}
	for _, b := range slices.Sorted(maps.Keys(a.input.buttons)) {
		if a.input.buttons[b] {
			a.push(event.PointerButton{Target: e.Target, Button: b, X: a.input.px, Y: a.input.py})
		}
	}
	a.push(e)
}
