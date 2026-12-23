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
	"recursiveai.org/go/oneplatform/internal/accel"
	"recursiveai.org/go/oneplatform/internal/dbusmenu"
	"recursiveai.org/go/oneplatform/menu"
	"recursiveai.org/go/oneplatform/placement"
)

const (
	sniIface      = "org.kde.StatusNotifierItem"
	sniPath       = dbus.ObjectPath("/StatusNotifierItem")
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
	Menu []menu.Item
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
	// ItemID is the [menu.Item.ID] of a [TrayEventMenuItem].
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
	menu   *dbusmenu.Menu
	subs   []*dbus.Subscription
	native nativeTray // the icon where the services are not on a bus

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
	if d.native != nil {
		n, err := d.native.newTray(ctx, o)
		if err != nil {
			return nil, err
		}
		t := &Tray{d: d, opts: o, native: n, events: newQueue[TrayEvent]()}
		d.keepTray(t)
		go func() {
			for ev := range n.Events() {
				t.events.push(ev)
			}
			t.events.close()
		}()
		return t, nil
	}
	t := &Tray{d: d, opts: o, events: newQueue[TrayEvent]()}
	t.pixmaps = convertIcons(o.Icons)
	t.menu = dbusmenu.New(o.Menu, false, func(id string) { t.events.push(TrayEvent{Kind: TrayEventMenuItem, ItemID: id}) })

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
			t.registerAgain(rctx, svc)
		}
	})
	if err == nil {
		t.subs = append(t.subs, sub)
	}
	if !d.onClose(func() { t.Close() }) {
		return fail(ErrClosed)
	}
	d.keepTray(t)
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

// registerAgain registers with a watcher that has just appeared. It can own
// its name before it answers calls, so a failure is tried again for two
// seconds.
func (t *Tray) registerAgain(ctx context.Context, svc string) {
	for try := 0; try < 10 && t.register(ctx, svc) != nil; try++ {
		select {
		case <-ctx.Done():
			return
		case <-t.conn.Done():
			return
		case <-time.After(200 * time.Millisecond):
		}
	}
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
					return nil, &dbus.Error{Name: dbus.ErrorNameInvalidArgs, Text: "Scroll(i, s)"}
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
	return t.conn.Export(menuPath, t.menu.Interface())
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
	if t.native != nil {
		t.update()
		return
	}
	t.emit(sniPath, sniIface, "NewTitle")
}

// SetIconName changes the themed icon name.
func (t *Tray) SetIconName(name string) {
	t.mu.Lock()
	t.opts.IconName = name
	t.mu.Unlock()
	if t.native != nil {
		t.update()
		return
	}
	t.emit(sniPath, sniIface, "NewIcon")
}

// SetIcons replaces the icon pictures; see [TrayOptions.Icons].
func (t *Tray) SetIcons(icons []image.Image) {
	px := convertIcons(icons)
	t.mu.Lock()
	t.pixmaps, t.opts.Icons = px, icons
	t.mu.Unlock()
	if t.native != nil {
		t.update()
		return
	}
	t.emit(sniPath, sniIface, "NewIcon")
}

// SetTooltip changes the hover text.
func (t *Tray) SetTooltip(tip Tooltip) {
	t.mu.Lock()
	t.opts.Tooltip = tip
	t.mu.Unlock()
	if t.native != nil {
		t.update()
		return
	}
	t.emit(sniPath, sniIface, "NewToolTip")
}

// SetStatus changes the item's prominence.
func (t *Tray) SetStatus(s TrayStatus) {
	t.mu.Lock()
	t.opts.Status = s
	t.mu.Unlock()
	if t.native != nil {
		t.update()
		return
	}
	t.emit(sniPath, sniIface, "NewStatus", s.String())
}

// SetMenu replaces the context menu. Items whose ID is unchanged keep their
// identity at the host.
func (t *Tray) SetMenu(items []menu.Item) {
	t.mu.Lock()
	t.opts.Menu = items
	t.mu.Unlock()
	if t.native != nil {
		t.native.SetMenu(items)
		return
	}
	rev := t.menu.Set(items)
	t.emit(menuPath, dbusmenu.Iface, "LayoutUpdated", rev, int32(0))
}

// Update replaces the item's title, icons, tooltip, status and menu; o.ID is
// ignored.
func (t *Tray) Update(o TrayOptions) {
	if t.native == nil {
		t.SetTitle(o.Title)
		t.SetIconName(o.IconName)
		t.SetIcons(o.Icons)
		t.SetTooltip(o.Tooltip)
		t.SetStatus(o.Status)
		t.SetMenu(o.Menu)
		return
	}
	t.mu.Lock()
	o.ID = t.opts.ID
	t.opts = o
	t.mu.Unlock()
	t.update()
	t.native.SetMenu(o.Menu)
}

func (t *Tray) update() {
	t.mu.Lock()
	o := t.opts
	t.mu.Unlock()
	t.native.Update(o)
}

// Trays returns every icon [Desktop.NewTray] made, oldest first, those since
// closed included. It is for tests and tools that inspect a running program.
func (d *Desktop) Trays() []*Tray {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]*Tray(nil), d.shown...)
}

func (d *Desktop) keepTray(t *Tray) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.native != nil {
		// The system keeps one icon: a new one replaces the last.
		for _, old := range d.shown {
			old.mu.Lock()
			old.closed = true
			old.mu.Unlock()
		}
	}
	d.shown = append(d.shown, t)
}

// Closed reports whether the icon has been removed.
func (t *Tray) Closed() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.closed
}

// Menu returns the menu as last set. The caller must not change it.
// With [Tray.Choose] it lets a test or tool inspect and drive a running program.
func (t *Tray) Menu() []menu.Item {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.opts.Menu
}

// Choose runs the menu item at path as if the user had picked it: path lists
// the labels from the top menu down. It
// reports false for an item that does not exist, is hidden or disabled, or
// opens a submenu, and for a closed tray. It is for tests and tools that drive
// a running program.
func (t *Tray) Choose(path ...string) bool {
	t.mu.Lock()
	items, closed := t.opts.Menu, t.closed
	t.mu.Unlock()
	if closed {
		return false
	}
	if _, drawn := t.native.(*standTray); t.native != nil && !drawn {
		return t.native.Choose(path...)
	}
	for i, name := range path {
		var hit *menu.Item
		for k := range items {
			if items[k].Kind != menu.Separator && !items[k].Hidden && accel.PlainLabel(items[k].Label) == accel.PlainLabel(name) {
				hit = &items[k]
				break
			}
		}
		if hit == nil || hit.Disabled {
			return false
		}
		if i == len(path)-1 {
			if len(hit.Children) > 0 {
				return false
			}
			t.events.push(TrayEvent{Kind: TrayEventMenuItem, ItemID: hit.ID})
			return true
		}
		items = hit.Children
	}
	return false
}

// Bounds returns the icon's rectangle in desktop pixels where the system tells
// it; on a session bus it does not and the result is false.
func (t *Tray) Bounds() (placement.Rect, bool) {
	if t.native != nil {
		r, ok := t.native.Bounds()
		return placement.Rect{X: r.Min.X, Y: r.Min.Y, Width: r.Dx(), Height: r.Dy()}, ok
	}
	return placement.Rect{}, false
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
	if t.native != nil {
		return t.native.Close()
	}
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
