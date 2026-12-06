//go:build windows

package winshell

import (
	"context"
	"image"
	"runtime"
	"sync"

	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

const (
	regionClass   = "OnePlatform.Region"
	wmLButtonDown = 0x0201
	wmLButtonUp   = 0x0202
	wmRButtonDown = 0x0204
	wmMouseMove   = 0x0200
	wmPaint       = 0x000F
	wmEraseBkgnd  = 0x0014
	wmSetCursor   = 0x0020
	vkEscape      = 0x1B
	regionTimer   = 1
)

// ErrRegionCancelled means the user pressed Escape or the right button.
var ErrRegionCancelled = ErrCancelled

var (
	regionOnce sync.Once
	regionProc uintptr
	regionErr  error
	regionMu   sync.Mutex
	regions    = map[uintptr]*region{}
	regionNew  *region
)

type region struct {
	origin     w32.Point // screen position of the overlay's top left
	start, cur w32.Point // client coordinates
	dragging   bool
	result     chan regionResult
	finished   bool
	dim, edge  uintptr
}

type regionResult struct {
	rect image.Rectangle // screen pixels
	err  error
}

// SelectRegion covers the desktop with a dimmed overlay and returns the
// rectangle the user drags with the left button, in screen pixels. Escape or
// the right button cancels with [ErrCancelled]. ctx ends the wait.
func SelectRegion(ctx context.Context) (image.Rectangle, error) {
	res := make(chan regionResult, 1)
	stop := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		r := &region{result: res}
		if err := r.run(stop); err != nil {
			res <- regionResult{err: err}
		}
	}()
	select {
	case r := <-res:
		return r.rect, r.err
	case <-ctx.Done():
		close(stop)
		return image.Rectangle{}, ctx.Err()
	}
}

func (r *region) run(stop <-chan struct{}) error {
	w32.SetPerMonitorDPIAwareV2()
	regionOnce.Do(func() {
		regionProc = w32.NewCallback(regionDispatch)
		cn := w32.UTF16(regionClass)
		c := w32.WndClassEx{WndProc: regionProc, Instance: w32.ModuleHandle(), ClassName: &cn[0], Cursor: w32.LoadCursor(w32.IDC_CROSS)}
		_, regionErr = w32.RegisterClassEx(&c)
	})
	if regionErr != nil {
		return regionErr
	}
	x, y, w, h := w32.GetSystemMetrics(76), w32.GetSystemMetrics(77), w32.GetSystemMetrics(78), w32.GetSystemMetrics(79)
	r.origin = w32.Point{X: int32(x), Y: int32(y)}
	r.dim, r.edge = w32.CreateSolidBrush(0), w32.CreateSolidBrush(0xFFFFFF)
	defer w32.DeleteObject(r.dim)
	defer w32.DeleteObject(r.edge)
	cn := w32.UTF16(regionClass)
	regionMu.Lock()
	regionNew = r
	regionMu.Unlock()
	hw, err := w32.CreateWindowEx(w32.WS_EX_TOPMOST|w32.WS_EX_LAYERED|0x80 /* TOOLWINDOW */, &cn[0], &cn[0], w32.WS_POPUP,
		int32(x), int32(y), int32(w), int32(h), 0, 0, w32.ModuleHandle())
	regionMu.Lock()
	regionNew = nil
	regionMu.Unlock()
	if err != nil {
		return err
	}
	w32.SetLayeredAlpha(hw, 90)
	w32.ShowWindow(hw, w32.SW_SHOW)
	w32.SetForegroundWindow(hw)
	// The key may go to another window if the system refuses the focus, so
	// Escape is polled rather than waited for as a message.
	w32.KeyTapped(vkEscape) // clear a tap from before the overlay
	w32.SetTimer(hw, regionTimer, 10)
	go func() { <-stop; w32.PostMessage(hw, wmClose, 0, 0) }()
	var m w32.Msg
	for w32.GetMessage(&m) {
		w32.TranslateMessage(&m)
		w32.DispatchMessage(&m)
	}
	return nil
}

func regionDispatch(h uintptr, msg uint32, wp, lp uintptr) uintptr {
	regionMu.Lock()
	r := regions[h]
	if r == nil && regionNew != nil {
		r = regionNew
		regions[h] = r
	}
	regionMu.Unlock()
	if r == nil {
		return w32.DefWindowProc(h, msg, wp, lp)
	}
	pt := w32.Point{X: int32(int16(lp & 0xFFFF)), Y: int32(int16((lp >> 16) & 0xFFFF))}
	switch msg {
	case wmEraseBkgnd:
		return 1
	case wmPaint:
		var ps w32.PaintStruct
		dc := w32.BeginPaint(h, &ps)
		cl, _ := w32.GetClientRect(h)
		w32.FillRect(dc, cl, r.dim)
		if r.dragging {
			w32.FrameRect(dc, r.rect(), r.edge)
		}
		w32.EndPaint(h, &ps)
		return 0
	case wmLButtonDown:
		r.start, r.cur, r.dragging = pt, pt, true
		w32.SetCapture(h)
		return 0
	case wmMouseMove:
		if r.dragging {
			r.cur = pt
			w32.InvalidateRect(h, nil)
		}
		return 0
	case wmLButtonUp:
		if r.dragging {
			r.cur, r.dragging = pt, false
			w32.ReleaseCapture()
			rc := r.rect()
			r.finish(h, regionResult{rect: image.Rect(int(rc.Left)+int(r.origin.X), int(rc.Top)+int(r.origin.Y), int(rc.Right)+int(r.origin.X), int(rc.Bottom)+int(r.origin.Y))})
		}
		return 0
	case wmRButtonDown:
		r.finish(h, regionResult{err: ErrCancelled})
		return 0
	case wmTimer:
		if w32.KeyTapped(vkEscape) {
			r.finish(h, regionResult{err: ErrCancelled})
		}
		return 0
	case wmClose:
		w32.DestroyWindow(h)
		return 0
	case wmDestroy:
		regionMu.Lock()
		delete(regions, h)
		regionMu.Unlock()
		w32.PostQuitMessage(0)
		return 0
	}
	return w32.DefWindowProc(h, msg, wp, lp)
}

// rect is the dragged rectangle in client coordinates, normalised.
func (r *region) rect() w32.Rect {
	l, t, rt, b := r.start.X, r.start.Y, r.cur.X, r.cur.Y
	if rt < l {
		l, rt = rt, l
	}
	if b < t {
		t, b = b, t
	}
	return w32.Rect{Left: l, Top: t, Right: rt, Bottom: b}
}

// finish reports once, then closes the overlay before the caller captures
// anything, so the picture never holds the overlay.
func (r *region) finish(h uintptr, res regionResult) {
	if r.finished {
		return
	}
	r.finished = true
	w32.DestroyWindow(h)
	r.result <- res
}
