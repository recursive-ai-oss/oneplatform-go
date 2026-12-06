package shell

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"os"
	"sync"
	"time"

	"recursiveai.org/go/oneplatform/dbus"
)

const (
	sniIface      = "org.kde.StatusNotifierItem"
	sniPath       = dbus.ObjectPath("/StatusNotifierItem")
	menuIface     = "com.canonical.dbusmenu"
	menuPath      = dbus.ObjectPath("/MenuBar")
	watcherPath   = dbus.ObjectPath("/StatusNotifierWatcher")
	watcherKDE    = "org.kde.StatusNotifierWatcher"
	watcherFreeDK = "org.freedesktop.StatusNotifierWatcher"
)

// TrayStatus is how prominently the tray shows an item.
type TrayStatus uint8

// Tray statuses (StatusNotifierItem, Status).
const (
	// TrayActive is the normal state, the zero value.
	TrayActive TrayStatus = iota
	// TrayPassive asks the host to tuck the item away.
	TrayPassive
	// TrayNeedsAttention asks the host to draw attention to the item.
	TrayNeedsAttention
)

// String returns the protocol's status name: "Active", "Passive" or "NeedsAttention".
func (s TrayStatus) String() string {
	return [...]string{"Active", "Passive", "NeedsAttention"}[s%3]
}

// Tooltip is the text a tray icon shows on hover.
type Tooltip struct {
	// Title is the first line.
	Title string
	// Text is the body.
	Text string
}

// TrayOptions describes a tray icon.
type TrayOptions struct {
	// ID identifies the item to the tray host, for instance the application
	// id; it is what the StatusNotifierItem "Id" property says.
	ID string
	// Title is the item's name for the user, for example in a list of
	// hidden items.
	Title string
	// IconName is a themed icon name; empty uses only Icons.
	IconName string
	// Icons are the image pictures used when IconName is empty or not in
	// the theme, at one or more sizes. Colours are converted to
	// non-premultiplied ARGB, the format the protocol carries.
	Icons []image.Image
	// Tooltip is shown on hover.
	Tooltip Tooltip
	// Status is the item's prominence; the zero value is [TrayActive].
	Status TrayStatus
	// Menu is the context menu.
	Menu []MenuItem
	// IconFile is the path of an .ico file; it is used on Windows when set,
	// before Icons, and ignored elsewhere.
	IconFile string
}

// TrayEventKind says what the user did to a tray icon.
type TrayEventKind uint8

// Tray event kinds.
const (
	// TrayEventActivate is a primary click (Activate).
	TrayEventActivate TrayEventKind = iota + 1
	// TrayEventSecondary is a middle click (SecondaryActivate).
	TrayEventSecondary
	// TrayEventContextMenu is a request for a context menu the host cannot
	// draw itself (ContextMenu); programs normally rely on [TrayOptions.Menu].
	TrayEventContextMenu
	// TrayEventScroll is a scroll over the icon.
	TrayEventScroll
	// TrayEventMenuItem is a click on a menu item; see [TrayEvent.ItemID].
	TrayEventMenuItem
)

// TrayEvent is something the user did to the icon or its menu.
type TrayEvent struct {
	// Kind says what happened.
	Kind TrayEventKind
	// X and Y are the screen position of the click for the activation kinds,
	// as the host reports them (often 0, 0).
	X, Y int
	// ItemID is the [MenuItem.ID] of a [TrayEventMenuItem].
	ItemID string
	// Delta and Horizontal describe a [TrayEventScroll]: the amount and
	// whether it was a horizontal scroll.
	Delta      int
	Horizontal bool
}

// Tray is an icon in the desktop's system tray. Methods may be called from any
// goroutine.
type Tray struct {
	d      *Desktop
	conn   *dbus.Conn
	own    bool
	name   string
	events *queue[TrayEvent]
	menu   *dbusMenu
	subs   []*dbus.Subscription

	mu       sync.Mutex
	opts     TrayOptions
	pixmaps  []sniPixmap
	closed   bool
	watchers string // the watcher service the item registered with
}

type sniPixmap struct {
	Width, Height int32
	Data          []byte
}

type sniTooltip struct {
	Icon    string
	Pixmaps []sniPixmap
	Title   string
	Text    string
}

// NewTray shows an icon in the system tray. It fails with an
// [*UnavailableError] naming the StatusNotifierWatcher when the session has no
// tray host. The icon is removed when the Tray or the Desktop closes, and
// registers again if the tray host restarts.
func (d *Desktop) NewTray(ctx context.Context, o TrayOptions) (*Tray, error) {
	t := &Tray{d: d, opts: o, events: newQueue[TrayEvent]()}
	t.pixmaps = convertIcons(o.Icons)
	t.menu = newDBusMenu(o.Menu, func(id string) { t.events.push(TrayEvent{Kind: TrayEventMenuItem, ItemID: id}) })

	// One connection per icon: the item's object path is fixed
	// (/StatusNotifierItem), so two icons cannot share a connection.
	if d.addr != "" {
		c, err := dbus.Dial(ctx, d.addr)
		if err != nil {
			t.events.close()
			return nil, err
		}
		t.conn, t.own = c, true
	} else {
		d.mu.Lock()
		d.trays++
		first := d.trays == 1
		d.mu.Unlock()
		if !first {
			t.events.close()
			return nil, fmt.Errorf("shell: a Desktop over WithConn serves one tray icon")
		}
		t.conn = d.conn
	}
	fail := func(err error) (*Tray, error) {
		t.shutdown()
		return nil, err
	}
	svc, err := t.findWatcher(ctx)
	if err != nil {
		return fail(err)
	}
	if err := t.export(); err != nil {
		return fail(err)
	}
	t.name = fmt.Sprintf("org.kde.StatusNotifierItem-%d-%d", os.Getpid(), d.tokens.Add(1))
	if r, err := t.conn.RequestName(ctx, t.name, dbus.NameDoNotQueue); err != nil || r != dbus.NamePrimaryOwner {
		if err == nil {
			err = fmt.Errorf("shell: bus name %s is taken", t.name)
		}
		return fail(err)
	}
	if err := t.register(ctx, svc); err != nil {
		return fail(err)
	}
	// A restarted tray host forgets its items: register again when the
	// watcher's name gets a new owner.
	sub, err := t.conn.Subscribe(ctx, dbus.MatchRule{Sender: "org.freedesktop.DBus", Interface: "org.freedesktop.DBus", Member: "NameOwnerChanged",
		Args: []dbus.ArgMatch{{Index: 0, Value: svc}}}, func(m *dbus.Message) {
		var name, old, new string
		if m.Store(&name, &old, &new) == nil && new != "" {
			rctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			t.register(rctx, svc)
		}
	})
	if err == nil {
		t.subs = append(t.subs, sub)
	}
	if !d.onClose(func() { t.Close() }) {
		return fail(ErrClosed)
	}
	return t, nil
}

func convertIcons(imgs []image.Image) []sniPixmap {
	out := make([]sniPixmap, 0, len(imgs))
	for _, im := range imgs {
		b := im.Bounds()
		w, h := b.Dx(), b.Dy()
		if w <= 0 || h <= 0 || w > 1024 || h > 1024 {
			continue
		}
		data := make([]byte, 0, w*h*4)
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				c := color.NRGBAModel.Convert(im.At(x, y)).(color.NRGBA)
				// ARGB32 in network byte order: alpha first.
				data = append(data, c.A, c.R, c.G, c.B)
			}
		}
		out = append(out, sniPixmap{int32(w), int32(h), data})
	}
	return out
}

// findWatcher returns the watcher service that has an owner.
func (t *Tray) findWatcher(ctx context.Context) (string, error) {
	var last error
	for _, svc := range []string{watcherKDE, watcherFreeDK} {
		has, err := t.conn.NameHasOwner(ctx, svc)
		if err == nil && has {
			return svc, nil
		}
		last = err
	}
	return "", &UnavailableError{Service: watcherKDE,
		Requirement: "a system tray: nothing owns org.kde.StatusNotifierWatcher on the session bus (the desktop's panel or a tray host must provide it)", Err: last}
}

func (t *Tray) register(ctx context.Context, svc string) error {
	_, err := t.conn.Call(ctx, dbus.NewMethodCall(svc, watcherPath, svc, "RegisterStatusNotifierItem", t.name))
	t.mu.Lock()
	t.watchers = svc
	t.mu.Unlock()
	return unavailable(err, svc, svc, "a system tray host")
}

// Events returns the channel of what the user does to the icon; it is closed
// when the tray closes.
func (t *Tray) Events() <-chan TrayEvent { return t.events.out }

func (t *Tray) get(f func(o *TrayOptions) any) func() (any, error) {
	return func() (any, error) {
		t.mu.Lock()
		defer t.mu.Unlock()
		return f(&t.opts), nil
	}
}

func (t *Tray) export() error {
	pos := func(call *dbus.Message) (int32, int32) {
		var x, y int32
		call.Store(&x, &y)
		return x, y
	}
	push := func(k TrayEventKind) func(*dbus.Message) ([]any, error) {
		return func(call *dbus.Message) ([]any, error) {
			x, y := pos(call)
			t.events.push(TrayEvent{Kind: k, X: int(x), Y: int(y)})
			return nil, nil
		}
	}
	ro := func(name, sig string, f func(o *TrayOptions) any) dbus.Property {
		return dbus.Property{Name: name, Signature: dbus.Signature(sig), Access: dbus.AccessRead, Get: t.get(f)}
	}
	emptyPix := func() any { return []sniPixmap{} }
	sni := dbus.Interface{
		Name: sniIface,
		Methods: []dbus.Method{
			{Name: "ContextMenu", In: []dbus.Arg{{Name: "x", Signature: "i"}, {Name: "y", Signature: "i"}}, Handler: push(TrayEventContextMenu)},
			{Name: "Activate", In: []dbus.Arg{{Name: "x", Signature: "i"}, {Name: "y", Signature: "i"}}, Handler: push(TrayEventActivate)},
			{Name: "SecondaryActivate", In: []dbus.Arg{{Name: "x", Signature: "i"}, {Name: "y", Signature: "i"}}, Handler: push(TrayEventSecondary)},
			{Name: "Scroll", In: []dbus.Arg{{Name: "delta", Signature: "i"}, {Name: "orientation", Signature: "s"}}, Handler: func(call *dbus.Message) ([]any, error) {
				var delta int32
				var orient string
				if err := call.Store(&delta, &orient); err != nil {
					return nil, &dbus.Error{Name: dbus.ErrNameInvalidArgs, Text: "Scroll(i, s)"}
				}
				t.events.push(TrayEvent{Kind: TrayEventScroll, Delta: int(delta), Horizontal: orient == "horizontal"})
				return nil, nil
			}},
		},
		Signals: []dbus.Signal{{Name: "NewTitle"}, {Name: "NewIcon"}, {Name: "NewAttentionIcon"}, {Name: "NewOverlayIcon"},
			{Name: "NewToolTip"}, {Name: "NewStatus", Args: []dbus.Arg{{Name: "status", Signature: "s"}}}},
		Properties: []dbus.Property{
			ro("Category", "s", func(*TrayOptions) any { return "ApplicationStatus" }),
			ro("Id", "s", func(o *TrayOptions) any { return o.ID }),
			ro("Title", "s", func(o *TrayOptions) any { return o.Title }),
			ro("Status", "s", func(o *TrayOptions) any { return o.Status.String() }),
			ro("WindowId", "u", func(*TrayOptions) any { return uint32(0) }),
			ro("IconThemePath", "s", func(*TrayOptions) any { return "" }),
			ro("Menu", "o", func(*TrayOptions) any { return menuPath }),
			ro("ItemIsMenu", "b", func(*TrayOptions) any { return false }),
			ro("IconName", "s", func(o *TrayOptions) any { return o.IconName }),
			{Name: "IconPixmap", Signature: "a(iiay)", Access: dbus.AccessRead, Get: func() (any, error) {
				t.mu.Lock()
				defer t.mu.Unlock()
				return append([]sniPixmap{}, t.pixmaps...), nil
			}},
			ro("OverlayIconName", "s", func(*TrayOptions) any { return "" }),
			ro("OverlayIconPixmap", "a(iiay)", func(*TrayOptions) any { return emptyPix() }),
			ro("AttentionIconName", "s", func(*TrayOptions) any { return "" }),
			ro("AttentionIconPixmap", "a(iiay)", func(*TrayOptions) any { return emptyPix() }),
			ro("AttentionMovieName", "s", func(*TrayOptions) any { return "" }),
			ro("ToolTip", "(sa(iiay)ss)", func(o *TrayOptions) any {
				return sniTooltip{Pixmaps: []sniPixmap{}, Title: o.Tooltip.Title, Text: o.Tooltip.Text}
			}),
		},
	}
	if err := t.conn.Export(sniPath, sni); err != nil {
		return err
	}
	return t.conn.Export(menuPath, t.menuInterface())
}

// emit sends a signal, ignoring a closed connection: the item may be going
// away.
func (t *Tray) emit(path dbus.ObjectPath, iface, member string, body ...any) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	t.conn.EmitSignal(ctx, path, iface, member, body...)
}

// SetTitle changes the item's title.
func (t *Tray) SetTitle(title string) {
	t.mu.Lock()
	t.opts.Title = title
	t.mu.Unlock()
	t.emit(sniPath, sniIface, "NewTitle")
}

// SetIconName changes the themed icon name.
func (t *Tray) SetIconName(name string) {
	t.mu.Lock()
	t.opts.IconName = name
	t.mu.Unlock()
	t.emit(sniPath, sniIface, "NewIcon")
}

// SetIcons replaces the icon pictures; see [TrayOptions.Icons].
func (t *Tray) SetIcons(icons []image.Image) {
	px := convertIcons(icons)
	t.mu.Lock()
	t.pixmaps = px
	t.mu.Unlock()
	t.emit(sniPath, sniIface, "NewIcon")
}

// SetTooltip changes the hover text.
func (t *Tray) SetTooltip(tip Tooltip) {
	t.mu.Lock()
	t.opts.Tooltip = tip
	t.mu.Unlock()
	t.emit(sniPath, sniIface, "NewToolTip")
}

// SetStatus changes the item's prominence.
func (t *Tray) SetStatus(s TrayStatus) {
	t.mu.Lock()
	t.opts.Status = s
	t.mu.Unlock()
	t.emit(sniPath, sniIface, "NewStatus", s.String())
}

// SetMenu replaces the context menu. Items whose ID is unchanged keep their
// identity at the host.
func (t *Tray) SetMenu(items []MenuItem) {
	rev := t.menu.set(items)
	t.emit(menuPath, menuIface, "LayoutUpdated", rev, int32(0))
}

// Close removes the icon from the tray and ends the event channel. It is safe
// to call more than once.
func (t *Tray) Close() error {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return nil
	}
	t.closed = true
	t.mu.Unlock()
	t.shutdown()
	return nil
}

func (t *Tray) shutdown() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	for _, s := range t.subs {
		s.Close(ctx)
	}
	if t.conn != nil {
		t.conn.Unexport(sniPath)
		t.conn.Unexport(menuPath)
		if t.name != "" {
			t.conn.ReleaseName(ctx, t.name)
		}
		if t.own {
			t.conn.Close()
		}
	}
	t.events.close()
}

// menuInterface builds the com.canonical.dbusmenu interface (version 3).
func (t *Tray) menuInterface() dbus.Interface {
	m := t.menu
	bad := func(text string) error { return &dbus.Error{Name: dbus.ErrNameInvalidArgs, Text: text} }
	return dbus.Interface{
		Name: menuIface,
		Methods: []dbus.Method{
			{Name: "GetLayout",
				In:  []dbus.Arg{{Name: "parentId", Signature: "i"}, {Name: "recursionDepth", Signature: "i"}, {Name: "propertyNames", Signature: "as"}},
				Out: []dbus.Arg{{Name: "revision", Signature: "u"}, {Name: "layout", Signature: "(ia{sv}av)"}},
				Handler: func(call *dbus.Message) ([]any, error) {
					var parent, depth int32
					var names []string
					if err := call.Store(&parent, &depth, &names); err != nil {
						return nil, bad("GetLayout(i, i, as)")
					}
					rev, node, ok := m.layout(parent, depth, names)
					if !ok {
						return nil, bad("unknown menu item")
					}
					return []any{rev, node}, nil
				}},
			{Name: "GetGroupProperties",
				In:  []dbus.Arg{{Name: "ids", Signature: "ai"}, {Name: "propertyNames", Signature: "as"}},
				Out: []dbus.Arg{{Name: "properties", Signature: "a(ia{sv})"}},
				Handler: func(call *dbus.Message) ([]any, error) {
					var ids []int32
					var names []string
					if err := call.Store(&ids, &names); err != nil {
						return nil, bad("GetGroupProperties(ai, as)")
					}
					return []any{m.groupProps(ids, names)}, nil
				}},
			{Name: "GetProperty",
				In:  []dbus.Arg{{Name: "id", Signature: "i"}, {Name: "name", Signature: "s"}},
				Out: []dbus.Arg{{Name: "value", Signature: "v"}},
				Handler: func(call *dbus.Message) ([]any, error) {
					var id int32
					var name string
					if err := call.Store(&id, &name); err != nil {
						return nil, bad("GetProperty(i, s)")
					}
					g := m.groupProps([]int32{id}, []string{name})
					if len(g) == 0 || len(g[0].Props) == 0 {
						return nil, bad("no such property")
					}
					return []any{g[0].Props[name]}, nil
				}},
			{Name: "Event",
				In: []dbus.Arg{{Name: "id", Signature: "i"}, {Name: "eventId", Signature: "s"}, {Name: "data", Signature: "v"}, {Name: "timestamp", Signature: "u"}},
				Handler: func(call *dbus.Message) ([]any, error) {
					var id int32
					var kind string
					var data dbus.Variant
					var ts uint32
					if err := call.Store(&id, &kind, &data, &ts); err != nil {
						return nil, bad("Event(i, s, v, u)")
					}
					if !m.event(id, kind) {
						return nil, bad("unknown menu item")
					}
					return nil, nil
				}},
			{Name: "EventGroup",
				In:  []dbus.Arg{{Name: "events", Signature: "a(isvu)"}},
				Out: []dbus.Arg{{Name: "idErrors", Signature: "ai"}},
				Handler: func(call *dbus.Message) ([]any, error) {
					var evs []menuEvent
					if err := call.Store(&evs); err != nil {
						return nil, bad("EventGroup(a(isvu))")
					}
					errs := []int32{}
					for _, e := range evs {
						if !m.event(e.ID, e.Kind) {
							errs = append(errs, e.ID)
						}
					}
					return []any{errs}, nil
				}},
			{Name: "AboutToShow",
				In:  []dbus.Arg{{Name: "id", Signature: "i"}},
				Out: []dbus.Arg{{Name: "needUpdate", Signature: "b"}},
				Handler: func(call *dbus.Message) ([]any, error) {
					var id int32
					if err := call.Store(&id); err != nil {
						return nil, bad("AboutToShow(i)")
					}
					return []any{false}, nil
				}},
			{Name: "AboutToShowGroup",
				In:  []dbus.Arg{{Name: "ids", Signature: "ai"}},
				Out: []dbus.Arg{{Name: "updatesNeeded", Signature: "ai"}, {Name: "idErrors", Signature: "ai"}},
				Handler: func(call *dbus.Message) ([]any, error) {
					var ids []int32
					if err := call.Store(&ids); err != nil {
						return nil, bad("AboutToShowGroup(ai)")
					}
					errs := []int32{}
					for _, id := range ids {
						if len(m.groupProps([]int32{id}, nil)) == 0 {
							errs = append(errs, id)
						}
					}
					return []any{[]int32{}, errs}, nil
				}},
		},
		Signals: []dbus.Signal{
			{Name: "ItemsPropertiesUpdated", Args: []dbus.Arg{{Name: "updatedProps", Signature: "a(ia{sv})"}, {Name: "removedProps", Signature: "a(ias)"}}},
			{Name: "LayoutUpdated", Args: []dbus.Arg{{Name: "revision", Signature: "u"}, {Name: "parent", Signature: "i"}}},
			{Name: "ItemActivationRequested", Args: []dbus.Arg{{Name: "id", Signature: "i"}, {Name: "timestamp", Signature: "u"}}},
		},
		Properties: []dbus.Property{
			{Name: "Version", Signature: "u", Access: dbus.AccessRead, Get: func() (any, error) { return uint32(3), nil }},
			{Name: "TextDirection", Signature: "s", Access: dbus.AccessRead, Get: func() (any, error) { return "ltr", nil }},
			{Name: "Status", Signature: "s", Access: dbus.AccessRead, Get: func() (any, error) { return "normal", nil }},
			{Name: "IconThemePath", Signature: "as", Access: dbus.AccessRead, Get: func() (any, error) { return []string{}, nil }},
		},
	}
}

// menuEvent is one element of an EventGroup call, (isvu).
type menuEvent struct {
	ID    int32
	Kind  string
	Data  dbus.Variant
	Stamp uint32
}
