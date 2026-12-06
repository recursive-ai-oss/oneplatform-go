//go:build windows

package shell

import (
	"context"
	"errors"
	"fmt"
	"image"
	"strconv"
	"strings"
	"sync"

	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
	"recursiveai.org/go/oneplatform/internal/winmenu"
	"recursiveai.org/go/oneplatform/internal/winshell"
)

// WindowsDesktop is the Windows implementation of the desktop services: a
// tray icon with a native menu, notifications, file dialogs, global hotkeys,
// screenshots and opening addresses. Windows has no session bus, so none of
// the services can be missing at run time except where noted. It is safe for
// concurrent use; make one with [OpenWindows] and close it to remove every
// icon and release every hotkey.
//
// Events arrive on channels like those of [Desktop]: each is closed when the
// desktop is closed and buffers without bound.
type WindowsDesktop struct {
	loop *winshell.Loop

	mu       sync.Mutex
	closed   bool
	tray     *WindowsTray
	temp     *winshell.Tray // temporary icon of a notification sent without a tray
	notes    map[string]*winshell.Tray
	defs     map[string]string // default action per notification
	hotkeys  []int
	events   *queue[NotificationEvent]
	shortcut *queue[ShortcutEvent]
}

// OpenWindows starts the Windows desktop services. It starts one thread that
// owns the hidden window every icon and hotkey is tied to.
func OpenWindows() (*WindowsDesktop, error) {
	l, err := winshell.New()
	if err != nil {
		return nil, &UnavailableError{Service: "Windows shell", Requirement: "a desktop session", Err: err}
	}
	return &WindowsDesktop{loop: l, notes: map[string]*winshell.Tray{}, defs: map[string]string{},
		events: newQueue[NotificationEvent](), shortcut: newQueue[ShortcutEvent]()}, nil
}

// Close removes the tray icon and any notification icon, releases the
// hotkeys and closes every events channel. It is safe to call more than once.
func (d *WindowsDesktop) Close() error {
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return nil
	}
	d.closed = true
	t := d.tray
	d.mu.Unlock()
	if t != nil {
		t.events.close()
	}
	d.loop.Close()
	d.events.close()
	d.shortcut.close()
	return nil
}

func (d *WindowsDesktop) live() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return ErrClosed
	}
	return nil
}

// ---- tray ----

// WindowsTray is a notification-area icon. Methods may be called from any
// goroutine.
type WindowsTray struct {
	d      *WindowsDesktop
	t      *winshell.Tray
	events *queue[TrayEvent]
}

func trayItems(items []MenuItem) []winmenu.Item {
	out := make([]winmenu.Item, len(items))
	for i, it := range items {
		out[i] = winmenu.Item{ID: it.ID, Label: it.Label, Shortcut: it.Shortcut, Separator: it.Kind == MenuSeparator,
			Check: it.Kind == MenuCheck, Checked: it.Checked, Disabled: it.Disabled, Hidden: it.Hidden,
			Children: trayItems(it.Children)}
	}
	return out
}

func trayOpts(o TrayOptions) winshell.TrayOptions {
	tip := o.Tooltip.Title
	if o.Tooltip.Text != "" {
		if tip != "" {
			tip += "\n"
		}
		tip += o.Tooltip.Text
	}
	if tip == "" {
		tip = o.Title
	}
	return winshell.TrayOptions{Tooltip: tip, Images: o.Icons, IconFile: o.IconFile, Menu: trayItems(o.Menu)}
}

// NewTray shows a tray icon. The tooltip is [Tooltip.Title] then
// [Tooltip.Text] on a second line (the shell cuts it at 127 characters),
// falling back to [TrayOptions.Title]. The icon is the image of
// [TrayOptions.Icons] nearest the small-icon size, [TrayOptions.IconFile],
// or the system's generic icon. A program has one icon: a second call
// replaces the first. IconName and Status have no Windows meaning and are
// ignored.
func (d *WindowsDesktop) NewTray(ctx context.Context, o TrayOptions) (*WindowsTray, error) {
	if err := d.live(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	d.mu.Lock()
	old := d.tray
	d.tray = nil
	d.mu.Unlock()
	if old != nil {
		old.Close()
	}
	tr := &WindowsTray{d: d, events: newQueue[TrayEvent]()}
	t, err := d.loop.AddTray(trayOpts(o), func(e winshell.Event) {
		switch e.Kind {
		case winshell.TrayActivate:
			tr.events.push(TrayEvent{Kind: TrayEventActivate, X: e.X, Y: e.Y})
		case winshell.TraySecondary:
			tr.events.push(TrayEvent{Kind: TrayEventSecondary, X: e.X, Y: e.Y})
		case winshell.TrayMenuItem:
			tr.events.push(TrayEvent{Kind: TrayEventMenuItem, ItemID: e.ID})
		case winshell.BalloonClicked, winshell.BalloonClosed:
			d.balloonEvent(e)
		}
	})
	if err != nil {
		if errors.Is(err, winshell.ErrClosed) {
			return nil, ErrClosed
		}
		return nil, &UnavailableError{Service: "Windows notification area", Requirement: "a running shell", Err: err}
	}
	tr.t = t
	d.mu.Lock()
	d.tray = tr
	d.mu.Unlock()
	return tr, nil
}

// Events returns the channel of what the user did to the icon and its menu:
// [TrayEventActivate] for a left click or Enter, [TrayEventSecondary] for a
// middle click, [TrayEventMenuItem] for a menu choice. The channel closes with
// the tray.
func (t *WindowsTray) Events() <-chan TrayEvent { return t.events.out }

// Update replaces tooltip, icon and menu together.
func (t *WindowsTray) Update(o TrayOptions) { t.t.Update(trayOpts(o)) }

// SetMenu replaces the context menu. Items are rebuilt as native menu items;
// a menu item's [MenuItem.Icon] is not shown on Windows.
func (t *WindowsTray) SetMenu(items []MenuItem) { t.t.SetMenu(trayItems(items)) }

// Bounds returns the icon's rectangle in screen pixels, or false when the
// shell does not place it (hidden in the overflow flyout, the rectangle is the
// flyout's button).
func (t *WindowsTray) Bounds() (image.Rectangle, bool) {
	r, ok := t.t.Bounds()
	if !ok {
		return image.Rectangle{}, false
	}
	return image.Rect(int(r.Left), int(r.Top), int(r.Right), int(r.Bottom)), true
}

// Choose runs the menu item at path as if the user had picked it: path lists
// the labels from the top menu down, compared without mnemonic markers. It
// reports false for an item that does not exist, is disabled or opens a
// submenu.
func (t *WindowsTray) Choose(path ...string) bool { return t.t.Choose(path) }

// Close removes the icon and closes the events channel.
func (t *WindowsTray) Close() error {
	t.t.Close()
	t.events.close()
	t.d.mu.Lock()
	if t.d.tray == t {
		t.d.tray = nil
	}
	t.d.mu.Unlock()
	return nil
}

// ---- notifications ----

// Windows limits of a balloon notification
// (https://learn.microsoft.com/windows/win32/api/shellapi/ns-shellapi-notifyicondataw):
// the title holds 63 UTF-16 units and the text 255.
const (
	// WindowsNotificationTitleMax is the longest title shown; longer ones are cut.
	WindowsNotificationTitleMax = 63
	// WindowsNotificationBodyMax is the longest body shown; longer ones are cut.
	WindowsNotificationBodyMax = 255
)

// Notify shows a notification through the program's tray icon, or through a
// temporary icon when there is no tray; the temporary icon goes when the
// notification is dismissed, clicked or closed. A notification with an ID
// already on screen replaces it. Windows balloons carry no buttons, so a
// notification with [Notification.Actions] is an [*UnavailableError]. A click
// on the notification arrives as a [NotificationEvent] carrying
// [Notification.DefaultAction]; a dismissal as a closed event.
func (d *WindowsDesktop) Notify(ctx context.Context, n Notification) error {
	if err := d.live(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if n.ID == "" {
		return fmt.Errorf("shell: notification needs an ID")
	}
	if len(n.Actions) > 0 {
		return &UnavailableError{Service: "Windows notification buttons", Requirement: "a packaged application with toast notifications"}
	}
	// A packaged application can ask Windows whether it may show
	// notifications (ToastNotifier.Setting); an unpackaged one has no notifier
	// and shows the balloon.
	if _, _, packaged := w32.CurrentPackage(); packaged {
		if s, err := w32.ToastSetting(); err == nil && s != "Enabled" {
			return &NotificationsDisabledError{Setting: s}
		}
	}
	d.mu.Lock()
	tr := d.tray
	d.mu.Unlock()
	var ic *winshell.Tray
	if tr != nil {
		ic = tr.t
	} else {
		var err error
		d.mu.Lock()
		ic = d.temp
		d.mu.Unlock()
		if ic == nil {
			ic, err = d.loop.AddTray(winshell.TrayOptions{Tooltip: n.Title}, func(e winshell.Event) { d.balloonEvent(e) })
			if err != nil {
				return &UnavailableError{Service: "Windows notification area", Requirement: "a running shell", Err: err}
			}
			d.mu.Lock()
			d.temp = ic
			d.mu.Unlock()
		}
	}
	d.mu.Lock()
	d.notes[n.ID] = ic
	d.defs[n.ID] = n.DefaultAction
	d.mu.Unlock()
	ic.Balloon(n.ID, n.Title, n.Body)
	return nil
}

// balloonEvent turns the shell's balloon callbacks into notification events.
func (d *WindowsDesktop) balloonEvent(e winshell.Event) {
	d.mu.Lock()
	act := d.defs[e.ID]
	delete(d.notes, e.ID)
	delete(d.defs, e.ID)
	temp := d.temp
	d.mu.Unlock()
	switch e.Kind {
	case winshell.BalloonClicked:
		if act != "" {
			d.events.push(NotificationEvent{ID: e.ID, Action: act})
		} else {
			d.events.push(NotificationEvent{ID: e.ID, Closed: true, Reason: CloseDismissed})
		}
	case winshell.BalloonClosed:
		d.events.push(NotificationEvent{ID: e.ID, Closed: true, Reason: CloseExpired})
	}
	d.dropTemp(temp)
}

// dropTemp removes the temporary notification icon once no notification is
// left on it. It runs off the loop thread so that Close, which waits for the
// loop, cannot deadlock with it.
func (d *WindowsDesktop) dropTemp(t *winshell.Tray) {
	if t == nil {
		return
	}
	d.mu.Lock()
	for _, ic := range d.notes {
		if ic == t {
			d.mu.Unlock()
			return
		}
	}
	d.temp = nil
	d.mu.Unlock()
	go t.Close()
}

// CloseNotification withdraws a notification. Closing one that is gone is not
// an error.
func (d *WindowsDesktop) CloseNotification(ctx context.Context, id string) error {
	if err := d.live(); err != nil {
		return err
	}
	d.mu.Lock()
	ic := d.notes[id]
	delete(d.notes, id)
	delete(d.defs, id)
	temp := d.temp
	d.mu.Unlock()
	if ic != nil {
		ic.ClearBalloon()
		d.events.push(NotificationEvent{ID: id, Closed: true, Reason: CloseRequested})
	}
	d.dropTemp(temp)
	return nil
}

// NotificationEvents returns the channel of clicks and dismissals. It closes
// with the desktop.
func (d *WindowsDesktop) NotificationEvents() <-chan NotificationEvent { return d.events.out }

// ---- global hotkeys ----

// BindShortcuts registers global hotkeys with RegisterHotKey. A shortcut's
// Trigger is the chord in the portal's text form: modifiers CTRL, ALT, SHIFT,
// LOGO joined with "+" before a key, for example "CTRL+ALT+k" or "F9"
// (a key alone is allowed). The chord keeps working while any program has
// the focus, and holding it reports one press. Presses and releases arrive
// on [WindowsDesktop.ShortcutEvents].
//
// A Trigger that is empty or cannot be read is [ErrInvalidShortcut]. A chord
// another program holds is an [*UnavailableError]; the shortcuts of the same
// call bound before it are released again. Binding again adds to the set;
// shortcuts live until the desktop is closed or [WindowsDesktop.UnbindShortcuts].
func (d *WindowsDesktop) BindShortcuts(ctx context.Context, shortcuts []Shortcut) ([]BoundShortcut, error) {
	if err := d.live(); err != nil {
		return nil, err
	}
	type parsed struct {
		s     Shortcut
		chord winshell.Chord
		text  string
	}
	var ps []parsed
	for _, s := range shortcuts {
		if s.ID == "" || strings.TrimSpace(s.Trigger) == "" {
			return nil, fmt.Errorf("%w: shortcut %q needs a trigger", ErrInvalidShortcut, s.ID)
		}
		c, text, err := winshell.ParseChord(s.Trigger)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidShortcut, err)
		}
		ps = append(ps, parsed{s, c, text})
	}
	var handles []int
	out := make([]BoundShortcut, 0, len(ps))
	for _, p := range ps {
		id := p.s.ID
		h, err := d.loop.BindHotkey(id, p.chord, func(e winshell.Event) {
			d.shortcut.push(ShortcutEvent{ID: e.ID, Pressed: e.Kind == winshell.HotkeyPressed})
		})
		if err != nil {
			for _, h := range handles {
				d.loop.UnbindHotkey(h)
			}
			if errors.Is(err, winshell.ErrInUse) {
				return nil, &UnavailableError{Service: "Global hotkey " + p.text, Requirement: "a chord no other program holds", Err: err}
			}
			return nil, err
		}
		handles = append(handles, h)
		out = append(out, BoundShortcut{ID: id, Trigger: p.text})
	}
	d.mu.Lock()
	d.hotkeys = append(d.hotkeys, handles...)
	d.mu.Unlock()
	return out, nil
}

// UnbindShortcuts releases every hotkey bound so far.
func (d *WindowsDesktop) UnbindShortcuts() {
	d.mu.Lock()
	hs := d.hotkeys
	d.hotkeys = nil
	d.mu.Unlock()
	for _, h := range hs {
		d.loop.UnbindHotkey(h)
	}
}

// ShortcutEvents returns the channel of hotkey presses and releases. It
// closes with the desktop.
func (d *WindowsDesktop) ShortcutEvents() <-chan ShortcutEvent { return d.shortcut.out }

// ---- file dialogs ----

// ParentHWND returns the [FileDialog.ParentWindow] form of a Windows window
// handle, such as the Window value of the window system's native handle.
func ParentHWND(hwnd uintptr) string { return "hwnd:" + strconv.FormatUint(uint64(hwnd), 16) }

func parentHWND(s string) uintptr {
	if v, ok := strings.CutPrefix(s, "hwnd:"); ok {
		if n, err := strconv.ParseUint(v, 16, 64); err == nil {
			return uintptr(n)
		}
	}
	return 0
}

func (d *WindowsDesktop) dialog(ctx context.Context, kind winshell.DialogKind, dlg FileDialog) (Selection, error) {
	if err := d.live(); err != nil {
		return Selection{}, err
	}
	spec := winshell.DialogSpec{Kind: kind, Title: dlg.Title, AcceptLabel: dlg.AcceptLabel, Owner: parentHWND(dlg.ParentWindow),
		StartDir: dlg.StartDir, FileName: dlg.FileName, CurrentFilter: dlg.CurrentFilter, Multiple: dlg.Multiple}
	for _, f := range dlg.Filters {
		spec.Filters = append(spec.Filters, winshell.Filter{Name: f.Name, Globs: f.Globs})
	}
	paths, err := winshell.RunDialog(ctx, spec)
	if errors.Is(err, winshell.ErrCancelled) {
		return Selection{}, ErrCancelled
	}
	if err != nil {
		return Selection{}, err
	}
	sel := Selection{Paths: paths}
	for _, p := range paths {
		sel.URIs = append(sel.URIs, fileURI(p))
	}
	return sel, nil
}

// fileURI is the file: URI of a Windows path.
func fileURI(p string) string {
	p = strings.ReplaceAll(p, `\`, "/")
	var b strings.Builder
	b.WriteString("file:///")
	for i := 0; i < len(p); i++ {
		c := p[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("-._~/:", c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// OpenFile shows the common file open dialog (IFileOpenDialog). Filters list
// their Globs ("*.png"); MIME types have no Windows meaning and are ignored.
// ParentWindow is [ParentHWND] of the owner, which the dialog is modal to.
// [ErrCancelled] reports a dismissed dialog; cancelling ctx closes the dialog
// and returns the context's error. [FileDialog.Modeless] is ignored.
func (d *WindowsDesktop) OpenFile(ctx context.Context, dlg FileDialog) (Selection, error) {
	return d.dialog(ctx, winshell.OpenFile, dlg)
}

// OpenFolder shows the folder picker.
func (d *WindowsDesktop) OpenFolder(ctx context.Context, dlg FileDialog) (Selection, error) {
	return d.dialog(ctx, winshell.OpenFolder, dlg)
}

// SaveFile shows the save dialog (IFileSaveDialog). It asks before replacing a
// file, and appends the first filter's extension when the name has none.
func (d *WindowsDesktop) SaveFile(ctx context.Context, dlg FileDialog) (Selection, error) {
	return d.dialog(ctx, winshell.SaveFile, dlg)
}

// ---- opening addresses ----

// OpenURL hands an http, https, mailto or tel address to the program the user
// chose for it (ShellExecuteExW with the "open" verb). Anything else is
// [ErrInvalidURL] and nothing is launched.
func (d *WindowsDesktop) OpenURL(ctx context.Context, address string) error {
	if err := d.live(); err != nil {
		return err
	}
	if err := ValidateURL(address); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := w32.ShellExecute(address); err != nil {
		return &UnavailableError{Service: "Windows shell handler for " + address, Requirement: "a program registered for the address", Err: err}
	}
	return nil
}
