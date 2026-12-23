package sysinput

import (
	"context"
	"errors"
	"fmt"
	"recursiveai.org/go/oneplatform/event"
	"time"

	"recursiveai.org/go/oneplatform/internal/sysdesk"
	"recursiveai.org/go/oneplatform/internal/x11"
	"recursiveai.org/go/oneplatform/keys"
)

// xtest sends input through the XTEST extension.
type xtest struct {
	c    *x11.Conn
	x    *x11.XTest
	root x11.Window
}

func unavailableX(why string) error {
	return &UnavailableError{Service: serviceName, Requirement: why}
}

func openXTest(ctx context.Context, cfg config) (backend, error) {
	c, err := x11.Dial(ctx, cfg.display)
	if err != nil {
		return nil, fmt.Errorf("%w (%v)", unavailableX("a reachable X server: set DISPLAY or use WithDisplayName"), err)
	}
	x, err := x11.InitXTest(ctx, c)
	if err != nil {
		c.Close()
		if errors.Is(err, x11.ErrNoExtension) {
			return nil, unavailableX("an X server with the XTEST extension")
		}
		return nil, err
	}
	return &xtest{c: c, x: x, root: c.Screen(0).Root}, nil
}

func (b *xtest) name() Backend { return XTest }

func (b *xtest) close() error { return b.c.Close() }

func clamp16(v int) int16 {
	switch {
	case v > 32767:
		return 32767
	case v < -32768:
		return -32768
	}
	return int16(v)
}

// settle waits until the server has handled everything sent.
func (b *xtest) settle(ctx context.Context) error { return b.c.Sync(ctx) }

func (b *xtest) moveTo(ctx context.Context, x, y int) error {
	if err := b.x.FakeInput(x11.FakeMotionNotify, 0, 0, b.root, clamp16(x), clamp16(y)); err != nil {
		return err
	}
	return b.settle(ctx)
}

func (b *xtest) moveBy(ctx context.Context, dx, dy int) error {
	if err := b.x.FakeInput(x11.FakeMotionNotify, 1, 0, b.root, clamp16(dx), clamp16(dy)); err != nil {
		return err
	}
	return b.settle(ctx)
}

// xButton is the X button number: 1 left, 2 middle, 3 right, 8 back and 9
// forward (Xorg's convention for the thumb buttons); 4 to 7 are the wheel.
func xButton(b event.Button) uint8 {
	switch b {
	case event.ButtonLeft:
		return 1
	case event.ButtonMiddle:
		return 2
	case event.ButtonRight:
		return 3
	case event.ButtonBack:
		return 8
	}
	return 9
}

func (b *xtest) button(ctx context.Context, btn event.Button, down bool) error {
	typ := x11.FakeButtonRelease
	if down {
		typ = x11.FakeButtonPress
	}
	if err := b.x.FakeInput(typ, xButton(btn), 0, 0, 0, 0); err != nil {
		return err
	}
	return b.settle(ctx)
}

// maxNotches bounds one Scroll call so a huge count cannot flood the server.
const maxNotches = 10000

func (b *xtest) scroll(ctx context.Context, dx, dy int) error {
	// X reports the wheel as buttons 4 (up), 5 (down), 6 (left), 7 (right).
	for _, a := range [...]struct {
		n        int
		pos, neg uint8
	}{{dy, 5, 4}, {dx, 7, 6}} {
		btn, n := a.pos, a.n
		if n < 0 {
			btn, n = a.neg, -n
		}
		if n > maxNotches {
			return fmt.Errorf("%w: %d notches", ErrInvalid, n)
		}
		for i := 0; i < n; i++ {
			if err := b.x.FakeInput(x11.FakeButtonPress, btn, 0, 0, 0, 0); err != nil {
				return err
			}
			if err := b.x.FakeInput(x11.FakeButtonRelease, btn, 0, 0, 0, 0); err != nil {
				return err
			}
		}
	}
	return b.settle(ctx)
}

// keycode is the X key code of a key: the evdev code plus 8, which is how the
// evdev X keyboard driver numbers keys.
func (b *xtest) keycode(k keys.Key) (uint8, error) {
	code := k.Evdev() + 8
	set := b.c.Setup()
	if code < int(set.MinKeycode) || code > int(set.MaxKeycode) {
		return 0, fmt.Errorf("%w: key %v has no key code on this server", ErrInvalid, k)
	}
	return uint8(code), nil
}

func (b *xtest) key(ctx context.Context, k keys.Key, down bool) error {
	code, err := b.keycode(k)
	if err != nil {
		return err
	}
	typ := x11.FakeKeyRelease
	if down {
		typ = x11.FakeKeyPress
	}
	if err := b.x.FakeInput(typ, code, 0, 0, 0, 0); err != nil {
		return err
	}
	return b.settle(ctx)
}

// typeText binds each character to a spare key code for the length of its key
// stroke, as the XTEST route has no other way to type a character no key makes.
// A target that does not follow keyboard-map changes sees nothing for them.
func (b *xtest) typeText(ctx context.Context, text string) error {
	set := b.c.Setup()
	count := int(set.MaxKeycode) - int(set.MinKeycode) + 1
	m, err := b.c.GetKeyboardMapping(ctx, set.MinKeycode, uint8(count))
	if err != nil {
		return err
	}
	per := m.KeysymsPerKeycode
	if per <= 0 || len(m.Keysyms) < count*per {
		return errors.New("sysinput: the server's keyboard map is malformed")
	}
	// A key code with no symbols is free; failing that borrow the last one and
	// put its symbols back afterwards.
	spare := count - 1
	for i := 0; i < count; i++ {
		free := true
		for _, s := range m.Keysyms[i*per : (i+1)*per] {
			if s != 0 {
				free = false
				break
			}
		}
		if free {
			spare = i
			break
		}
	}
	code := x11.KeyCode(int(set.MinKeycode) + spare)
	original := append([]uint32(nil), m.Keysyms[spare*per:(spare+1)*per]...)
	defer func() {
		_ = b.c.ChangeKeyboardMapping(code, per, original)
		_ = b.settle(context.WithoutCancel(ctx))
	}()
	syms := make([]uint32, per)
	for _, r := range text {
		sym, _ := keysymOf(r)
		for i := range syms {
			syms[i] = sym
		}
		if err := b.c.ChangeKeyboardMapping(code, per, syms); err != nil {
			return err
		}
		if err := b.x.FakeInput(x11.FakeKeyPress, uint8(code), 0, 0, 0, 0); err != nil {
			return err
		}
		if err := b.x.FakeInput(x11.FakeKeyRelease, uint8(code), 0, 0, 0, 0); err != nil {
			return err
		}
		if err := b.settle(ctx); err != nil {
			return err
		}
		// Give the target time to read the new mapping before it changes again.
		select {
		case <-time.After(20 * time.Millisecond):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

var _ = sysdesk.ErrUnavailable
