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
	"sync/atomic"

	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
	"recursiveai.org/go/oneplatform/internal/winmenu"
	"recursiveai.org/go/oneplatform/internal/winshell"
	"recursiveai.org/go/oneplatform/menu"
)

// winDesktop is the Windows implementation of the desktop services: a
// tray icon with a native menu, notifications, file dialogs, global hotkeys,
// screenshots and opening addresses. Windows has no session bus, so none of
// the services can be missing at run time except where noted. It is safe for
// concurrent use; make one with [openWindows] and close it to remove every
// icon and release every hotkey.
//
// Events arrive on channels like those of [Desktop]: each is closed when the
// desktop is closed and buffers without bound.
type winDesktop struct {
	loop *winshell.Loop

	mu       sync.Mutex
	closed   bool
	tray     *winIcon
	temp     *winshell.Tray // temporary icon of a notification sent without a tray
	notes    map[string]*winshell.Tray
	toasts   map[string]*w32.Toast // a packaged application's notifications
	defs     map[string]string     // default action per notification
	hotkeys  []int
	events   *queue[NotificationEvent]
	shortcut *queue[ShortcutEvent]
}

// openWindows starts the Windows desktop services. It starts one thread that
// owns the hidden window every icon and hotkey is tied to.
func openWindows() (*winDesktop, error) {
	l, err := winshell.New()
	if err != nil {
		return nil, &UnavailableError{Service: "Windows shell", Requirement: "a desktop session", Err: err}
	}
	return &winDesktop{loop: l, notes: map[string]*winshell.Tray{}, toasts: map[string]*w32.Toast{}, defs: map[string]string{},
		events: newQueue[NotificationEvent](), shortcut: newQueue[ShortcutEvent]()}, nil
}

// Close removes the tray icon and any notification icon, releases the
// hotkeys and closes every events channel. It is safe to call more than once.
func (d *winDesktop) Close() error {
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

func (d *winDesktop) live() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return ErrClosed
	}
	return nil
}

// ---- tray ----

// winIcon is a notification-area icon. Methods may be called from any
// goroutine.
type winIcon struct {
	d      *winDesktop
	t      *winshell.Tray
	events *queue[TrayEvent]
}

func trayItems(items []menu.Item) []winmenu.Item {
	out := make([]winmenu.Item, len(items))
	for i, it := range items {
		out[i] = winmenu.Item{ID: it.ID, Label: it.Label, Shortcut: it.Shortcut, Separator: it.Kind == menu.Separator,
			Check: it.Kind == menu.Check || it.Kind == menu.Radio, Checked: it.Checked, Disabled: it.Disabled, Hidden: it.Hidden,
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
func (d *winDesktop) NewTray(ctx context.Context, o TrayOptions) (*winIcon, error) {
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
	tr := &winIcon{d: d, events: newQueue[TrayEvent]()}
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
func (t *winIcon) Events() <-chan TrayEvent { return t.events.out }

// Update replaces tooltip, icon and menu together.
func (t *winIcon) Update(o TrayOptions) { t.t.Update(trayOpts(o)) }

// SetMenu replaces the context menu. Items are rebuilt as native menu items;
// a menu item's [menu.Item.Icon] is not shown on Windows.
func (t *winIcon) SetMenu(items []menu.Item) { t.t.SetMenu(trayItems(items)) }

// Bounds returns the icon's rectangle in screen pixels, or false when the
// shell does not place it (hidden in the overflow flyout, the rectangle is the
// flyout's button).
func (t *winIcon) Bounds() (image.Rectangle, bool) {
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
func (t *winIcon) Choose(path ...string) bool { return t.t.Choose(path) }

// Close removes the icon and closes the events channel.
func (t *winIcon) Close() error {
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

// Notify shows a notification. A packaged application's is a toast with its
// [Notification.Actions] as buttons. Without a package identity it goes through
// the program's tray icon, or a temporary one that goes when the notification
// does; that kind carries no buttons, so [Notification.Actions] is then an
// [*UnavailableError]. A notification with an ID already shown replaces it. A
// click arrives as a [NotificationEvent] carrying the button's ID or
// [Notification.DefaultAction]; a dismissal as a closed event.
func (d *winDesktop) Notify(ctx context.Context, n Notification) error {
	if err := d.live(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if n.ID == "" {
		return fmt.Errorf("shell: notification needs an ID")
	}
	if _, _, packaged := w32.CurrentPackage(); packaged {
		// Only a packaged application can ask whether it may show toasts.
		if s, err := w32.ToastSetting(); err == nil && s != "Enabled" {
			return &NotificationsDisabledError{Setting: s}
		}
		return d.toast(n)
	}
	if len(n.Actions) > 0 {
		return &UnavailableError{Service: "Windows notification buttons", Requirement: "a packaged application with toast notifications"}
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

// toast shows n as a toast of the packaged application.
func (d *winDesktop) toast(n Notification) error {
	id, def := n.ID, n.DefaultAction
	var shown *w32.Toast
	// Choosing a toast also dismisses it; only the choice is reported.
	var chosen atomic.Bool
	// forget drops the toast once the user is done with it, unless another has
	// taken its ID.
	forget := func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		if shown != nil && d.toasts[id] == shown {
			delete(d.toasts, id)
			shown.Release()
		}
	}
	d.mu.Lock()
	old := d.toasts[id]
	delete(d.toasts, id)
	d.mu.Unlock()
	if old != nil {
		old.Hide()
		old.Release()
	}
	t, err := w32.ShowToast(toastXML(n), func(args string) {
		chosen.Store(true)
		a, _ := ParseToastActivation([]string{args})
		action := a.Action
		if action == "" {
			action = def
		}
		if action != "" {
			d.events.push(NotificationEvent{ID: id, Action: action})
		} else {
			d.events.push(NotificationEvent{ID: id, Closed: true, Reason: CloseDismissed})
		}
		go forget()
	}, func(reason int) {
		// ToastDismissalReason: the user, the application, the time running
		// out. CloseNotification reports the application's own.
		if chosen.Load() {
			return
		}
		switch reason {
		case 0:
			d.events.push(NotificationEvent{ID: id, Closed: true, Reason: CloseDismissed})
			go forget()
		case 2:
			// The toast is still in the notification centre and can be chosen.
			d.events.push(NotificationEvent{ID: id, Closed: true, Reason: CloseExpired})
		}
	})
	if err != nil {
		return &UnavailableError{Service: "Windows toast notifications", Requirement: "a packaged application", Err: err}
	}
	d.mu.Lock()
	shown, d.toasts[id] = t, t
	d.mu.Unlock()
	return nil
}

// balloonEvent turns the shell's balloon callbacks into notification events.
func (d *winDesktop) balloonEvent(e winshell.Event) {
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
func (d *winDesktop) dropTemp(t *winshell.Tray) {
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
func (d *winDesktop) CloseNotification(ctx context.Context, id string) error {
	if err := d.live(); err != nil {
		return err
	}
	d.mu.Lock()
	ic := d.notes[id]
	delete(d.notes, id)
	t := d.toasts[id]
	delete(d.toasts, id)
	delete(d.defs, id)
	temp := d.temp
	d.mu.Unlock()
	if t != nil {
		t.Hide()
		t.Release()
		d.events.push(NotificationEvent{ID: id, Closed: true, Reason: CloseRequested})
	}
	if ic != nil {
		ic.ClearBalloon()
		d.events.push(NotificationEvent{ID: id, Closed: true, Reason: CloseRequested})
	}
	d.dropTemp(temp)
	return nil
}

// NotificationEvents returns the channel of clicks and dismissals. It closes
// with the desktop.
func (d *winDesktop) NotificationEvents() <-chan NotificationEvent { return d.events.out }

// ---- global hotkeys ----

// BindShortcuts registers global hotkeys with RegisterHotKey. A shortcut's
// Trigger is the chord in the portal's text form: modifiers CTRL, ALT, SHIFT,
// LOGO joined with "+" before a key, for example "CTRL+ALT+k" or "F9"
// (a key alone is allowed). The chord keeps working while any program has
// the focus, and holding it reports one press. Presses and releases arrive
// on [winDesktop.ShortcutEvents].
//
// A Trigger that is empty or cannot be read is [ErrInvalidShortcut]. A chord
// another program holds is an [*UnavailableError]; the shortcuts of the same
// call bound before it are released again. Binding again adds to the set;
// shortcuts live until the desktop is closed or [winDesktop.UnbindShortcuts].
func (d *winDesktop) BindShortcuts(ctx context.Context, shortcuts []Shortcut) ([]BoundShortcut, error) {
	bound, handles, err := d.bind(ctx, shortcuts, d.shortcut.push)
	if err != nil {
		return nil, err
	}
	d.mu.Lock()
	d.hotkeys = append(d.hotkeys, handles...)
	d.mu.Unlock()
	return bound, nil
}

// bind registers the chords, reporting to on, and returns the loop's handles.
func (d *winDesktop) bind(ctx context.Context, shortcuts []Shortcut, on func(ShortcutEvent)) ([]BoundShortcut, []int, error) {
	if err := d.live(); err != nil {
		return nil, nil, err
	}
	type parsed struct {
		s     Shortcut
		chord winshell.Chord
		text  string
	}
	var ps []parsed
	for _, s := range shortcuts {
		if s.ID == "" || strings.TrimSpace(s.Trigger) == "" {
			return nil, nil, fmt.Errorf("%w: shortcut %q needs a trigger", ErrInvalidShortcut, s.ID)
		}
		c, text, err := winshell.ParseChord(s.Trigger)
		if err != nil {
			return nil, nil, fmt.Errorf("%w: %v", ErrInvalidShortcut, err)
		}
		ps = append(ps, parsed{s, c, text})
	}
	var handles []int
	out := make([]BoundShortcut, 0, len(ps))
	for _, p := range ps {
		id := p.s.ID
		h, err := d.loop.BindHotkey(id, p.chord, func(e winshell.Event) {
			on(ShortcutEvent{ID: e.ID, Pressed: e.Kind == winshell.HotkeyPressed})
		})
		if err != nil {
			for _, h := range handles {
				d.loop.UnbindHotkey(h)
			}
			if errors.Is(err, winshell.ErrInUse) {
				return nil, nil, &UnavailableError{Service: "Global hotkey " + p.text, Requirement: "a chord no other program holds", Err: err}
			}
			return nil, nil, err
		}
		handles = append(handles, h)
		out = append(out, BoundShortcut{ID: id, Trigger: p.text})
	}
	return out, handles, nil
}

// UnbindShortcuts releases every hotkey bound so far.
func (d *winDesktop) UnbindShortcuts() {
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
func (d *winDesktop) ShortcutEvents() <-chan ShortcutEvent { return d.shortcut.out }

// ---- file dialogs ----

func parentHWND(s string) uintptr {
	if v, ok := strings.CutPrefix(s, "win32:"); ok {
		if n, err := strconv.ParseUint(v, 16, 64); err == nil {
			return uintptr(n)
		}
	}
	return 0
}

func (d *winDesktop) dialog(ctx context.Context, kind winshell.DialogKind, dlg FileDialog) (FileSelection, error) {
	if err := d.live(); err != nil {
		return FileSelection{}, err
	}
	spec := winshell.DialogSpec{Kind: kind, Title: dlg.Title, AcceptLabel: dlg.AcceptLabel, Owner: parentHWND(parentString(dlg.Parent)),
		StartDir: dlg.StartDir, FileName: dlg.FileName, CurrentFilter: dlg.CurrentFilter, Multiple: dlg.Multiple}
	for _, f := range dlg.Filters {
		spec.Filters = append(spec.Filters, winshell.Filter{Name: f.Name, Globs: f.Globs})
	}
	paths, err := winshell.RunDialog(ctx, spec)
	if errors.Is(err, winshell.ErrCancelled) {
		return FileSelection{}, ErrCanceled
	}
	if err != nil {
		return FileSelection{}, err
	}
	sel := FileSelection{Paths: paths}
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
// The dialog is modal to its Parent.
// [ErrCanceled] reports a dismissed dialog; cancelling ctx closes the dialog
// and returns the context's error. [FileDialog.Modeless] is ignored.
func (d *winDesktop) OpenFile(ctx context.Context, dlg FileDialog) (FileSelection, error) {
	return d.dialog(ctx, winshell.OpenFile, dlg)
}

// OpenFolder shows the folder picker.
func (d *winDesktop) OpenFolder(ctx context.Context, dlg FileDialog) (FileSelection, error) {
	return d.dialog(ctx, winshell.OpenFolder, dlg)
}

// SaveFile shows the save dialog (IFileSaveDialog). It asks before replacing a
// file, and appends the first filter's extension when the name has none.
func (d *winDesktop) SaveFile(ctx context.Context, dlg FileDialog) (FileSelection, error) {
	return d.dialog(ctx, winshell.SaveFile, dlg)
}

// ---- opening addresses ----

// OpenURL hands an http, https, mailto or tel address to the program the user
// chose for it (ShellExecuteExW with the "open" verb). Anything else is
// [ErrInvalidURL] and nothing is launched.
func (d *winDesktop) OpenURL(ctx context.Context, address string) error {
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
