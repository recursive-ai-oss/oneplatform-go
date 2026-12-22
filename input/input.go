// Package input sends system-wide input: pointer moves, buttons, wheel turns,
// keys and typed text that reach whichever program owns the window under the
// pointer or has the keyboard focus. It is for remote-desktop and automation
// tools, test drivers and anything else that acts on the whole desktop, not
// only on its own windows.
//
// On X11 the XTEST extension makes the events (they reach X windows only
// under Xwayland). On Wayland the XDG RemoteDesktop portal does, after the
// user accepts the desktop's dialog; the ScreenCast monitors give it absolute
// positions. Windows uses SendInput, and macOS posts Quartz events, which
// needs the Accessibility permission. A missing service or declined permission is always a typed error
// ([UnavailableError], [PermissionError]) that names what is missing and how to
// get it, never a silent no-op.
//
// Positions are desktop pixels, the ones the capture package's Displays
// report. Key names a physical key by its position on a US keyboard; TypeText
// sends characters whatever the layout, so any Unicode works, but the target
// sees text, not key presses. Calls return when the system took the event, not
// when the target handled it. An Input is safe for use from several
// goroutines; calls run one at a time.
package input

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"unicode/utf8"

	"recursiveai.org/go/oneplatform/dbus"
	"recursiveai.org/go/oneplatform/internal/sysdesk"
	"recursiveai.org/go/oneplatform/keys"
)

// Errors that say what is missing; see the internal package for the types.
type (
	// UnavailableError says a service the call needs is missing and what
	// would provide it. errors.Is(err, ErrUnavailable) matches it.
	UnavailableError = sysdesk.UnavailableError
	// PermissionError says the user has to grant something: a declined
	// consent dialog or an OS permission that is off. errors.Is matches both
	// ErrPermission and ErrUnavailable.
	PermissionError = sysdesk.PermissionError
)

var (
	// ErrUnavailable matches every error that says a service or permission is
	// missing.
	ErrUnavailable = sysdesk.ErrUnavailable
	// ErrPermission matches the errors that need the user to grant something.
	ErrPermission = sysdesk.ErrPermission
	// ErrClosed is returned by calls on a closed [Input].
	ErrClosed = errors.New("input: closed")
	// ErrInvalid is returned for an argument that cannot be sent: an unknown
	// key or button, or text that is empty or not valid UTF-8.
	ErrInvalid = errors.New("input: invalid argument")
)

// serviceName is the Service a missing-capability error names.
const serviceName = "System-wide input"

// Button is a mouse button.
type Button uint8

// The mouse buttons. Back and Forward are the thumb buttons.
const (
	Left Button = iota
	Right
	Middle
	Back
	Forward
)

// String returns the button's name.
func (b Button) String() string {
	if int(b) < len(buttonNames) {
		return buttonNames[b]
	}
	return fmt.Sprintf("Button(%d)", uint8(b))
}

var buttonNames = [...]string{"Left", "Right", "Middle", "Back", "Forward"}

// Backend is a way of sending input.
type Backend uint8

// The backends.
const (
	// Auto picks the portal when WAYLAND_DISPLAY is set (or there is no
	// DISPLAY), XTest otherwise.
	Auto Backend = iota
	// XTest is the X11 XTEST extension on DISPLAY.
	XTest
	// RemoteDesktopPortal is the XDG RemoteDesktop portal.
	RemoteDesktopPortal
	// Windows is SendInput, on Windows only. Auto picks it there.
	Windows
	// Quartz is the macOS event service (CGEventPost), on macOS only. Auto
	// picks it there. Positions are in points.
	Quartz
)

// String returns the backend's name.
func (b Backend) String() string {
	switch b {
	case Auto:
		return "Auto"
	case XTest:
		return "XTest"
	case RemoteDesktopPortal:
		return "RemoteDesktopPortal"
	case Windows:
		return "Windows"
	case Quartz:
		return "Quartz"
	}
	return fmt.Sprintf("Backend(%d)", uint8(b))
}

type config struct {
	backend  Backend
	relative bool
	display  string
	bus      *dbus.Conn
	parent   string
}

// Option changes how [Open] works.
type Option func(*config)

// WithBackend chooses the backend; the default is [Auto].
func WithBackend(b Backend) Option { return func(c *config) { c.backend = b } }

// WithRelativePointerOnly skips asking the portal for the screen's monitors,
// which absolute moves need, leaving only [Input.MoveBy]. The X11 backend
// ignores it. Without it the portal's consent dialog also covers the screen.
func WithRelativePointerOnly() Option { return func(c *config) { c.relative = true } }

// WithDisplay names the X display to use instead of DISPLAY.
func WithDisplay(name string) Option { return func(c *config) { c.display = name } }

// WithBus gives the portal backend the session bus connection to use instead
// of dialling the session bus. The caller keeps ownership and closes it. Set
// the application id the portal sees with [dbus.Conn.SetPortalApp] first.
func WithBus(c *dbus.Conn) Option { return func(o *config) { o.bus = c } }

// WithParentWindow names the window the portal's dialog belongs to, in the
// portal's "x11:<xid>" or "wayland:<handle>" form. The default is none.
func WithParentWindow(id string) Option { return func(c *config) { c.parent = id } }

// backend is what each way of sending input implements.
type backend interface {
	name() Backend
	moveTo(ctx context.Context, x, y int) error
	moveBy(ctx context.Context, dx, dy int) error
	button(ctx context.Context, b Button, down bool) error
	scroll(ctx context.Context, dx, dy int) error
	key(ctx context.Context, k keys.Key, down bool) error
	typeText(ctx context.Context, text string) error
	close() error
}

// Input sends system-wide input. Make one with [Open] and close it when done.
type Input struct {
	mu     sync.Mutex
	b      backend
	closed bool
}

// Open connects to the system's input service. On Wayland it waits for the
// user to answer the portal's dialog (bounded by ctx); declining returns a
// [PermissionError]. Closing the Input ends the portal session and with it the
// permission the user gave.
func Open(ctx context.Context, opts ...Option) (*Input, error) {
	var cfg config
	for _, o := range opts {
		o(&cfg)
	}
	bk := cfg.backend
	if bk == Auto {
		bk = XTest
		if runtime.GOOS == "windows" {
			bk = Windows
		} else if runtime.GOOS == "darwin" {
			bk = Quartz
		} else if sysdesk.WaylandSession() {
			bk = RemoteDesktopPortal
		}
	}
	var b backend
	var err error
	switch bk {
	case XTest, RemoteDesktopPortal:
		if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
			err = unavailableX(fmt.Sprintf("%v needs X11 or Wayland, which this system does not have", bk))
		} else if bk == XTest {
			b, err = openXTest(ctx, cfg)
		} else {
			b, err = openPortal(ctx, cfg)
		}
	case Windows:
		b, err = openWindows(ctx, cfg)
	case Quartz:
		b, err = openQuartz(ctx, cfg)
	default:
		err = fmt.Errorf("%w: unknown backend %v", ErrInvalid, bk)
	}
	if err != nil {
		return nil, err
	}
	return &Input{b: b}, nil
}

// Backend reports which backend the Input uses.
func (in *Input) Backend() Backend { return in.b.name() }

// do runs one call under the lock.
func (in *Input) do(f func(backend) error) error {
	in.mu.Lock()
	defer in.mu.Unlock()
	if in.closed {
		return ErrClosed
	}
	return f(in.b)
}

// MoveTo moves the pointer to desktop position (x, y). The portal backend
// needs the monitors, so it fails with an [UnavailableError] when the Input
// was opened with [WithRelativePointerOnly].
func (in *Input) MoveTo(ctx context.Context, x, y int) error {
	return in.do(func(b backend) error { return b.moveTo(ctx, x, y) })
}

// MoveBy moves the pointer by (dx, dy) pixels.
func (in *Input) MoveBy(ctx context.Context, dx, dy int) error {
	return in.do(func(b backend) error { return b.moveBy(ctx, dx, dy) })
}

// Button presses (down) or releases a mouse button.
func (in *Input) Button(ctx context.Context, b Button, down bool) error {
	if b > Forward {
		return fmt.Errorf("%w: mouse button %d", ErrInvalid, b)
	}
	return in.do(func(be backend) error { return be.button(ctx, b, down) })
}

// Click presses and releases a mouse button.
func (in *Input) Click(ctx context.Context, b Button) error {
	if err := in.Button(ctx, b, true); err != nil {
		return err
	}
	return in.Button(ctx, b, false)
}

// ClickAt moves the pointer to (x, y), then clicks.
func (in *Input) ClickAt(ctx context.Context, x, y int, b Button) error {
	if err := in.MoveTo(ctx, x, y); err != nil {
		return err
	}
	return in.Click(ctx, b)
}

// Scroll turns the wheel by whole notches: dx to the right (negative: left)
// and dy down (negative: up). Positive dy scrolls the content down, as a
// wheel rolled towards the user does.
func (in *Input) Scroll(ctx context.Context, dx, dy int) error {
	return in.do(func(b backend) error { return b.scroll(ctx, dx, dy) })
}

// Key presses (down) or releases a physical key, named by its position on a
// US keyboard. An unknown key, or one this system has no code for, is an
// [ErrInvalid].
func (in *Input) Key(ctx context.Context, k keys.Key, down bool) error {
	if !k.Valid() || k.Evdev() < 0 {
		return fmt.Errorf("%w: key %v has no code on this system", ErrInvalid, k)
	}
	return in.do(func(b backend) error { return b.key(ctx, k, down) })
}

// KeyPress presses and releases a key.
func (in *Input) KeyPress(ctx context.Context, k keys.Key) error {
	if err := in.Key(ctx, k, true); err != nil {
		return err
	}
	return in.Key(ctx, k, false)
}

// maxTypeText bounds one TypeText call.
const maxTypeText = 1 << 16

// TypeText types text into the focused window as characters, whatever the
// keyboard layout. The target sees text input, not the physical keys that
// would produce it; use [Input.KeyPress] for shortcuts. The text must be
// valid UTF-8, not empty and at most 64 KiB; newline and tab type Return and
// Tab, other control characters are refused.
func (in *Input) TypeText(ctx context.Context, text string) error {
	if text == "" || len(text) > maxTypeText || !utf8.ValidString(text) {
		return fmt.Errorf("%w: text must be 1 to %d bytes of valid UTF-8", ErrInvalid, maxTypeText)
	}
	for _, r := range text {
		if _, ok := keysymOf(r); !ok {
			return fmt.Errorf("%w: control character %U", ErrInvalid, r)
		}
	}
	return in.do(func(b backend) error { return b.typeText(ctx, text) })
}

// Close releases the connection (and the portal session, which ends the
// permission the user gave). It is safe to call twice.
func (in *Input) Close() error {
	in.mu.Lock()
	defer in.mu.Unlock()
	if in.closed {
		return nil
	}
	in.closed = true
	return in.b.close()
}

// keysymOf returns the X keysym that types r: Latin-1 as itself, other
// characters as Unicode keysyms (0x01000000 + code point), and newline and
// tab as Return and Tab.
func keysymOf(r rune) (uint32, bool) {
	switch {
	case r == '\n':
		return 0xff0d, true
	case r == '\t':
		return 0xff09, true
	case r >= 0x20 && r <= 0x7e, r >= 0xa0 && r <= 0xff:
		return uint32(r), true
	case r >= 0x100 && r <= 0x10ffff && !(r >= 0xd800 && r <= 0xdfff):
		return 0x01000000 | uint32(r), true
	}
	return 0, false
}
