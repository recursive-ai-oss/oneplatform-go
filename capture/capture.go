// Package capture lists the displays and takes screenshots of them.
//
// On X11 the displays are the RandR monitors and a capture reads the root
// window (under Xwayland that shows X windows only). On Wayland the XDG
// Screenshot portal captures the whole desktop in one image: Displays reports
// one display, id 0, with unknown (zero) bounds, and Capture may ask the
// user to confirm. Windows reads the composed screen, and macOS uses
// ScreenCaptureKit, which needs the Screen Recording permission; bounds there
// are in points. A missing service or declined permission is a typed
// error ([UnavailableError], [PermissionError]) that says what to do, never a
// silent empty image.
package capture

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"runtime"

	"recursiveai.org/go/oneplatform/dbus"
	"recursiveai.org/go/oneplatform/internal/sysdesk"
	"recursiveai.org/go/oneplatform/placement"
)

// UnavailableError says a service the call needs is missing and what would
// provide it. errors.Is(err, ErrUnavailable) matches it.
type UnavailableError struct {
	// Service names what is missing, such as "Screen capture".
	Service string
	// Requirement says how to get it.
	Requirement string
	// Interface and BusName are the D-Bus interface that is missing and the
	// bus name that should serve it; empty when what is missing is not on
	// D-Bus.
	Interface, BusName string
}

// Error says what failed and what is needed.
func (e *UnavailableError) Error() string { return e.Service + " is unavailable: " + e.Requirement }

// Is reports whether target is ErrUnavailable or errors.ErrUnsupported.
func (e *UnavailableError) Is(target error) bool {
	return target == ErrUnavailable || target == errors.ErrUnsupported
}

// PermissionError says the user has to grant something: a declined
// confirmation or a system permission that is off. errors.Is matches both
// ErrPermission and ErrUnavailable.
type PermissionError struct {
	// Permission names it, such as "Screen Recording".
	Permission string
	// Detail says what happened or how to grant it; it may be empty.
	Detail string
}

// Error names the permission and what happened.
func (e *PermissionError) Error() string {
	if e.Detail == "" {
		return e.Permission + " was not granted"
	}
	return e.Permission + " was not granted: " + e.Detail
}

// Is reports whether target is ErrPermission or ErrUnavailable.
func (e *PermissionError) Is(target error) bool {
	return target == ErrPermission || target == ErrUnavailable
}

var (
	// ErrUnavailable matches every error that says a service or permission is
	// missing.
	ErrUnavailable = sysdesk.ErrUnavailable
	// ErrPermission matches the errors that need the user to grant something.
	ErrPermission = sysdesk.ErrPermission
	// ErrNoSuchDisplay is returned for a display id that is not listed.
	ErrNoSuchDisplay = errors.New("capture: no such display")
)

const serviceName = "Screen capture"

// Display is one display.
type Display struct {
	// ID identifies the display; pass it back to [Capture]. It is opaque.
	ID int
	// Name is the display's name (an output name such as "HDMI-1"; on macOS
	// the screen's localized name), or "Display <n>" where the system gives
	// none.
	Name string
	// Bounds is the display's rectangle in desktop pixels. It is the zero
	// rectangle when the system does not say (Wayland's portal).
	Bounds placement.Rect
	// Scale is pixels per bounds unit; 1 when unknown.
	Scale float64
	// Primary reports whether this is the primary display. Displays lists the
	// primary one first.
	Primary bool
}

// Backend is a way of capturing.
type Backend uint8

// The backends.
const (
	// Auto picks the portal when WAYLAND_DISPLAY is set (or there is no
	// DISPLAY), X11 otherwise.
	Auto Backend = iota
	// X11 reads the root window through the core GetImage request.
	X11
	// ScreenshotPortal is the XDG Screenshot portal.
	ScreenshotPortal
	// Windows copies the screen with GDI, on Windows only. Auto picks it there.
	Windows
	// Quartz is the macOS capture service, on macOS only. Auto picks it there.
	Quartz
)

// String returns the backend's name.
func (b Backend) String() string {
	switch b {
	case Auto:
		return "Auto"
	case X11:
		return "X11"
	case ScreenshotPortal:
		return "ScreenshotPortal"
	case Windows:
		return "Windows"
	case Quartz:
		return "Quartz"
	}
	return fmt.Sprintf("Backend(%d)", uint8(b))
}

type config struct {
	backend     Backend
	display     string
	interactive bool
	bus         *dbus.Conn
	parent      Parent
}

// Option changes how [Displays] and [Capture] work.
type Option func(*config)

// WithBackend chooses the backend; the default is [Auto].
func WithBackend(b Backend) Option { return func(c *config) { c.backend = b } }

// WithDisplayName names the X display to use instead of DISPLAY.
func WithDisplayName(name string) Option { return func(c *config) { c.display = name } }

// WithInteractive, when on, makes the portal always ask the user to confirm,
// and lets them pick what to capture. When off, the default, the portal asks only when its
// policy says to (the first time, usually).
func WithInteractive(on bool) Option { return func(c *config) { c.interactive = on } }

// WithConn gives the portal backend the session bus connection to use instead
// of dialling the session bus. The caller keeps ownership and closes it. Set
// the application id the portal sees with [dbus.Conn.SetPortalApp] first.
func WithConn(c *dbus.Conn) Option { return func(o *config) { o.bus = c } }

// Parent is the window a portal's dialog belongs to. A *oneplatform.Window is
// one.
type Parent interface {
	// PortalParent returns the portal's "x11:<xid>" or "wayland:<handle>"
	// form, or "" for none.
	PortalParent() string
}

// WithParent names the window the portal's dialog belongs to; it is asked for
// its handle when the dialog is shown. The default is none.
func WithParent(p Parent) Option { return func(c *config) { c.parent = p } }

func resolve(opts []Option) (Backend, config) {
	var cfg config
	for _, o := range opts {
		o(&cfg)
	}
	b := cfg.backend
	if b == Auto {
		b = X11
		if runtime.GOOS == "windows" {
			b = Windows
		} else if runtime.GOOS == "darwin" {
			b = Quartz
		} else if sysdesk.WaylandSession() {
			b = ScreenshotPortal
		}
	}
	return b, cfg
}

// Displays lists the displays, primary first.
func Displays(ctx context.Context, opts ...Option) ([]Display, error) {
	b, cfg := resolve(opts)
	switch b {
	case X11:
		if runtime.GOOS == "windows" {
			return nil, &UnavailableError{Service: serviceName, Requirement: "an X server, which Windows does not have"}
		}
		return x11Displays(ctx, cfg)
	case Windows:
		return winDisplays(ctx)
	case Quartz:
		return quartzDisplays(ctx)
	case ScreenshotPortal:
		// The portal captures the whole desktop as one image and says nothing
		// about its layout.
		return []Display{{ID: 0, Name: "Desktop", Scale: 1, Primary: true}}, nil
	}
	return nil, fmt.Errorf("capture: unknown backend %v", b)
}

// Image is a captured screen: BGRA pixels, rows top to bottom, alpha 255.
type Image struct {
	// Width and Height are in pixels.
	Width, Height int
	// Pix holds Width*Height*4 bytes, blue first.
	Pix []byte
}

// Image returns the capture as a standard image (a copy, in NRGBA).
func (m *Image) Image() *image.NRGBA {
	out := image.NewNRGBA(image.Rect(0, 0, m.Width, m.Height))
	for i := 0; i+3 < len(m.Pix) && i+3 < len(out.Pix); i += 4 {
		out.Pix[i], out.Pix[i+1], out.Pix[i+2], out.Pix[i+3] = m.Pix[i+2], m.Pix[i+1], m.Pix[i], 255
	}
	return out
}

// WritePNG encodes the capture as a PNG.
func (m *Image) WritePNG(w io.Writer) error { return png.Encode(w, m.Image()) }

// Capture takes a screenshot of the display with the given id (from
// [Displays]). On Wayland the portal may ask the user to confirm; ctx bounds
// the wait, and a cancelled request returns a [PermissionError].
func Capture(ctx context.Context, display int, opts ...Option) (*Image, error) {
	b, cfg := resolve(opts)
	switch b {
	case X11:
		if runtime.GOOS == "windows" {
			return nil, &UnavailableError{Service: serviceName, Requirement: "an X server, which Windows does not have"}
		}
		return x11Capture(ctx, display, cfg)
	case Windows:
		return winCapture(ctx, display)
	case Quartz:
		return quartzCapture(ctx, display)
	case ScreenshotPortal:
		if display != 0 {
			return nil, fmt.Errorf("%w: the portal captures the whole desktop as display 0, not %d", ErrNoSuchDisplay, display)
		}
		return portalCapture(ctx, cfg)
	}
	return nil, fmt.Errorf("capture: unknown backend %v", b)
}

// parentString is the handle of the window, "" for none.
func (c config) parentString() string {
	if c.parent == nil {
		return ""
	}
	return c.parent.PortalParent()
}
