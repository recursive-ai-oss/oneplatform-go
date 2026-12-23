package sysinput

import (
	"context"
	"errors"
	"fmt"
	"recursiveai.org/go/oneplatform/event"
	"time"

	"recursiveai.org/go/oneplatform/dbus"
	"recursiveai.org/go/oneplatform/internal/portalreq"
	"recursiveai.org/go/oneplatform/keys"
)

const (
	ifaceRemote = "org.freedesktop.portal.RemoteDesktop"
	ifaceCast   = "org.freedesktop.portal.ScreenCast"
	ifaceSess   = "org.freedesktop.portal.Session"
)

// Device types of the RemoteDesktop portal (SelectDevices).
const (
	devKeyboard = 1
	devPointer  = 2
)

// stream is one ScreenCast monitor the user shared: absolute positions are
// given to the portal relative to a stream.
type stream struct {
	id          uint32
	x, y, w, h  int
	hasGeometry bool
}

// portal sends input through a RemoteDesktop portal session.
type portal struct {
	c       *dbus.Conn
	own     bool // the connection was dialled here
	session dbus.ObjectPath
	streams []stream
}

func variant(v any) dbus.Variant {
	x, err := dbus.MakeVariant(v)
	if err != nil {
		panic(err) // a literal of a basic type cannot fail
	}
	return x
}

func openPortal(ctx context.Context, cfg config) (backend, error) {
	p := &portal{c: cfg.bus}
	if p.c == nil {
		addr, err := dbus.SessionAddress()
		if err != nil {
			return nil, &UnavailableError{Service: serviceName, Requirement: "a session bus (DBUS_SESSION_BUS_ADDRESS) and the desktop's XDG RemoteDesktop portal"}
		}
		if p.c, err = dbus.Dial(ctx, addr); err != nil {
			return nil, &UnavailableError{Service: serviceName, Requirement: "a reachable session bus: " + err.Error()}
		}
		p.own = true
	}
	if err := p.start(ctx, cfg); err != nil {
		p.close()
		return nil, err
	}
	return p, nil
}

// notAvailable maps a failed portal call to the error that says what to install.
func notAvailable(err error) error {
	var de *dbus.Error
	if errors.As(err, &de) && (de.Name == dbus.ErrorNameUnknownMethod || de.Name == dbus.ErrorNameUnknownInterface ||
		de.Name == dbus.ErrorNameUnknownObject || de.Name == dbus.ErrorNameServiceUnknown || de.Name == dbus.ErrorNameNameHasNoOwner) {
		return &UnavailableError{Service: serviceName, Requirement: "the desktop's XDG RemoteDesktop portal backend (xdg-desktop-portal and a backend for your desktop)"}
	}
	return err
}

func (p *portal) start(ctx context.Context, cfg config) error {
	p.c.RegisterPortalApp(ctx)
	r, err := portalreq.Do(ctx, p.c, ifaceRemote, "CreateSession", nil,
		map[string]dbus.Variant{"session_handle_token": variant(portalreq.Token("oneplatform_session"))})
	if err != nil {
		return notAvailable(err)
	}
	if r.Code != 0 {
		return declined(r.Code)
	}
	p.session = sessionHandle(r.Results)
	if p.session == "" {
		return errors.New("sysinput: the portal gave no session handle")
	}
	r, err = portalreq.Do(ctx, p.c, ifaceRemote, "SelectDevices", []any{p.session},
		map[string]dbus.Variant{"types": variant(uint32(devKeyboard | devPointer))})
	if err != nil {
		return notAvailable(err)
	}
	if r.Code != 0 {
		return declined(r.Code)
	}
	if !cfg.relative {
		// The monitors give absolute moves their coordinate space.
		r, err = portalreq.Do(ctx, p.c, ifaceCast, "SelectSources", []any{p.session},
			map[string]dbus.Variant{"types": variant(uint32(1)), "multiple": variant(true)})
		if err != nil {
			return notAvailable(err)
		}
		if r.Code != 0 {
			return declined(r.Code)
		}
	}
	r, err = portalreq.Do(ctx, p.c, ifaceRemote, "Start", []any{p.session, cfg.parentString()}, nil)
	if err != nil {
		return notAvailable(err)
	}
	if r.Code != 0 {
		return declined(r.Code)
	}
	p.streams = parseStreams(r.Results["streams"])
	return nil
}

// declined is the error for a portal request that did not succeed: code 1 is
// the user saying no.
func declined(code uint32) error {
	if code == 1 {
		return &PermissionError{Permission: "Remote desktop access", Detail: "the desktop's dialog was declined or cancelled; accept it to let this program send input"}
	}
	return fmt.Errorf("sysinput: the portal ended the request (code %d)", code)
}

func sessionHandle(res map[string]dbus.Variant) dbus.ObjectPath {
	switch v := res["session_handle"].Value.(type) {
	case string:
		return dbus.ObjectPath(v)
	case dbus.ObjectPath:
		return v
	}
	return ""
}

// parseStreams reads the portal's a(ua{sv}): node id and properties. The
// position and size properties are (ii) pairs.
func parseStreams(v dbus.Variant) []stream {
	list, _ := v.Value.([]any)
	var out []stream
	for _, e := range list {
		var fields []any
		switch s := e.(type) {
		case dbus.Struct:
			fields = s
		case []any:
			fields = s
		}
		if len(fields) < 2 {
			continue
		}
		id, _ := fields[0].(uint32)
		st := stream{id: id}
		if props, ok := fields[1].(map[string]dbus.Variant); ok {
			px, py, okp := pair(props["position"])
			sw, sh, oks := pair(props["size"])
			st.x, st.y, st.w, st.h, st.hasGeometry = px, py, sw, sh, okp && oks
		}
		out = append(out, st)
	}
	return out
}

func pair(v dbus.Variant) (a, b int, ok bool) {
	var f []any
	switch s := v.Value.(type) {
	case dbus.Struct:
		f = s
	case []any:
		f = s
	}
	if len(f) != 2 {
		return 0, 0, false
	}
	x, ok1 := f[0].(int32)
	y, ok2 := f[1].(int32)
	return int(x), int(y), ok1 && ok2
}

func (p *portal) name() Backend { return RemoteDesktopPortal }

func (p *portal) close() error {
	var err error
	if p.session != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_, err = p.c.Call(ctx, dbus.NewMethodCall(portalreq.Dest, p.session, ifaceSess, "Close"))
		cancel()
	}
	if p.own {
		p.c.Close()
	}
	return err
}

// notify calls one of the RemoteDesktop Notify methods.
func (p *portal) notify(ctx context.Context, member string, args ...any) error {
	body := append([]any{p.session, map[string]dbus.Variant{}}, args...)
	_, err := p.c.Call(ctx, dbus.NewMethodCall(portalreq.Dest, portalreq.Path, ifaceRemote, member, body...))
	return err
}

func (p *portal) moveBy(ctx context.Context, dx, dy int) error {
	return p.notify(ctx, "NotifyPointerMotion", float64(dx), float64(dy))
}

func (p *portal) moveTo(ctx context.Context, x, y int) error {
	if len(p.streams) == 0 {
		return &UnavailableError{Service: serviceName, Requirement: "the screen's monitors for absolute positions: open the input without WithRelativePointerOnly and share the screen when the desktop asks"}
	}
	// The stream whose rectangle holds the point; the first when the portal
	// gave no geometry.
	s := p.streams[0]
	for _, c := range p.streams {
		if c.hasGeometry && x >= c.x && x < c.x+c.w && y >= c.y && y < c.y+c.h {
			s = c
			break
		}
	}
	return p.notify(ctx, "NotifyPointerMotionAbsolute", s.id, float64(x-s.x), float64(y-s.y))
}

// evdevButton is the Linux input event code of a mouse button; the thumb
// buttons are BTN_SIDE and BTN_EXTRA, which toolkits call back and forward.
func evdevButton(b event.Button) int32 {
	return [...]int32{0x110, 0x111, 0x112, 0x113, 0x114}[b]
}

func (p *portal) button(ctx context.Context, b event.Button, down bool) error {
	return p.notify(ctx, "NotifyPointerButton", evdevButton(b), pressed(down))
}

func pressed(down bool) uint32 {
	if down {
		return 1
	}
	return 0
}

func (p *portal) scroll(ctx context.Context, dx, dy int) error {
	if dx > maxNotches || dx < -maxNotches || dy > maxNotches || dy < -maxNotches {
		return fmt.Errorf("%w: more than %d notches", ErrInvalid, maxNotches)
	}
	if dy != 0 {
		if err := p.notify(ctx, "NotifyPointerAxisDiscrete", uint32(0), int32(dy)); err != nil {
			return err
		}
	}
	if dx != 0 {
		return p.notify(ctx, "NotifyPointerAxisDiscrete", uint32(1), int32(dx))
	}
	return nil
}

func (p *portal) key(ctx context.Context, k keys.Key, down bool) error {
	return p.notify(ctx, "NotifyKeyboardKeycode", int32(k.Evdev()), pressed(down))
}

func (p *portal) typeText(ctx context.Context, text string) error {
	for _, r := range text {
		sym, _ := keysymOf(r)
		if err := p.notify(ctx, "NotifyKeyboardKeysym", int32(sym), uint32(1)); err != nil {
			return err
		}
		if err := p.notify(ctx, "NotifyKeyboardKeysym", int32(sym), uint32(0)); err != nil {
			return err
		}
	}
	return nil
}
