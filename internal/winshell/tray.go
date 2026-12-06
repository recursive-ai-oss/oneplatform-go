//go:build windows

package winshell

import (
	"errors"
	"image"
	"strings"

	"recursiveai.org/go/oneplatform/internal/winmenu"

	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

// TrayOptions describes an icon. Icon is a BGRA bitmap source or an .ico path;
// with neither, the system's generic icon shows.
type TrayOptions struct {
	Tooltip  string
	Images   []image.Image
	IconFile string
	Menu     []winmenu.Item
}

// Tray is one notification-area icon.
type Tray struct {
	l       *Loop
	id      uint32
	on      func(Event)
	tip     string
	icon    uintptr
	ownIcon bool
	menu    *menuHandle
	added   bool
	balloon string
}

// AddTray puts an icon in the notification area. on receives the user's
// actions on the loop thread.
func (l *Loop) AddTray(o TrayOptions, on func(Event)) (*Tray, error) {
	var t *Tray
	var err error
	if !l.Do(func() {
		t = &Tray{l: l, id: l.nextTray, on: on}
		l.nextTray++
		t.apply(o)
		if !t.add() {
			err = errors.New("winshell: Shell_NotifyIcon refused the icon")
			return
		}
		l.trays[t.id] = t
	}) {
		return nil, ErrClosed
	}
	if err != nil {
		return nil, err
	}
	return t, nil
}

// apply sets tip, icon and menu from o; loop thread.
func (t *Tray) apply(o TrayOptions) {
	t.tip = o.Tooltip
	t.setIcon(o)
	t.setMenu(o.Menu)
}

func (t *Tray) setIcon(o TrayOptions) {
	old, hadOwn := t.icon, t.ownIcon
	size := w32.GetSystemMetrics(49) // SM_CXSMICON
	if size <= 0 {
		size = 16
	}
	switch {
	case o.IconFile != "":
		if h := w32.LoadIconFile(o.IconFile, size); h != 0 {
			t.icon, t.ownIcon = h, true
		}
	case len(o.Images) > 0:
		if h := iconFromImages(o.Images, size); h != 0 {
			t.icon, t.ownIcon = h, true
		}
	default:
		t.icon, t.ownIcon = w32.DefaultIcon(), false
	}
	if t.icon == 0 {
		t.icon, t.ownIcon = w32.DefaultIcon(), false
	}
	if hadOwn && old != t.icon {
		defer w32.DestroyIcon(old)
	}
}

func (t *Tray) setMenu(items []winmenu.Item) {
	if t.menu != nil && !t.l.tracking {
		t.menu.m.Destroy()
	}
	if len(items) == 0 {
		t.menu = nil
		return
	}
	t.menu = &menuHandle{items: items, m: winmenu.Build(items, false, 1)}
}

func (t *Tray) data(flags uint32) *w32.NotifyIconData {
	d := w32.NewNotifyIconData(t.l.hwnd, t.id)
	d.Flags = flags
	return d
}

// add registers the icon
// (https://learn.microsoft.com/windows/win32/api/shellapi/nf-shellapi-shell_notifyiconw).
func (t *Tray) add() bool {
	d := t.data(w32.NIF_MESSAGE | w32.NIF_ICON | w32.NIF_TIP | w32.NIF_SHOWTIP)
	d.CallbackMessage = msgTray
	d.Icon = t.icon
	w32.SetText(d.Tip[:], t.tip)
	if !w32.ShellNotifyIcon(w32.NIM_ADD, d) {
		return false
	}
	// The version 4 protocol is not selected: on current Windows 11 the shell
	// accepted NIM_SETVERSION and then sent no callbacks at all, while the
	// original protocol (wParam the icon id, lParam the mouse message) works.
	t.added = true
	return true
}

func (t *Tray) remove() {
	if t.added {
		w32.ShellNotifyIcon(w32.NIM_DELETE, t.data(0))
		t.added = false
	}
	if t.ownIcon {
		w32.DestroyIcon(t.icon)
		t.icon, t.ownIcon = 0, false
	}
	if t.menu != nil {
		t.menu.m.Destroy()
		t.menu = nil
	}
}

// Update replaces tooltip, icon and menu.
func (t *Tray) Update(o TrayOptions) bool {
	return t.l.Do(func() {
		t.apply(o)
		d := t.data(w32.NIF_ICON | w32.NIF_TIP | w32.NIF_SHOWTIP)
		d.Icon = t.icon
		w32.SetText(d.Tip[:], t.tip)
		w32.ShellNotifyIcon(w32.NIM_MODIFY, d)
	})
}

// SetMenu replaces the context menu.
func (t *Tray) SetMenu(items []winmenu.Item) bool {
	return t.l.Do(func() { t.setMenu(items) })
}

// Bounds returns the icon's screen rectangle
// (https://learn.microsoft.com/windows/win32/api/shellapi/nf-shellapi-shell_notifyicongetrect).
func (t *Tray) Bounds() (r w32.Rect, ok bool) {
	t.l.Do(func() { r, ok = w32.NotifyIconRect(t.l.hwnd, t.id) })
	return
}

// Balloon shows a notification on the icon. Title is cut at 63 and body at
// 255 UTF-16 units, the structure's limits. id comes back with the click.
func (t *Tray) Balloon(id, title, body string) bool {
	return t.l.Do(func() {
		d := t.data(w32.NIF_INFO)
		w32.SetText(d.InfoTitle[:], title)
		w32.SetText(d.Info[:], body)
		d.InfoFlags = 0x4 // NIIF_USER: the icon of the tray item
		d.BalloonIcon = t.icon
		d.InfoFlags |= 0x20 // NIIF_LARGE_ICON
		t.balloon = id
		w32.ShellNotifyIcon(w32.NIM_MODIFY, d)
	})
}

// ClearBalloon withdraws the balloon.
func (t *Tray) ClearBalloon() bool {
	return t.l.Do(func() {
		w32.ShellNotifyIcon(w32.NIM_MODIFY, t.data(w32.NIF_INFO)) // empty text hides it
		t.balloon = ""
	})
}

// Choose runs the menu item at path (labels from the top, compared without
// mnemonic markers) as if the user had picked it. It reports whether an
// enabled item was found.
func (t *Tray) Choose(path []string) bool {
	found := false
	t.l.Do(func() {
		if t.menu == nil {
			return
		}
		items := t.menu.items
		for i, name := range path {
			var hit *winmenu.Item
			for k := range items {
				if !items[k].Separator && plain(items[k].Label) == plain(name) {
					hit = &items[k]
					break
				}
			}
			if hit == nil || hit.Disabled {
				return
			}
			if i == len(path)-1 {
				if len(hit.Children) > 0 {
					return
				}
				found = true
				t.on(Event{Kind: TrayMenuItem, ID: hit.ID})
				return
			}
			items = hit.Children
		}
	})
	return found
}

// plain drops the mnemonic marker: "&Save" is "Save" and "&&" is "&".
func plain(s string) string {
	var b strings.Builder
	r := []rune(s)
	for i := 0; i < len(r); i++ {
		if r[i] == '&' {
			if i+1 < len(r) && r[i+1] == '&' {
				b.WriteRune('&')
				i++
			}
			continue
		}
		b.WriteRune(r[i])
	}
	return b.String()
}

// Close removes the icon.
func (t *Tray) Close() {
	t.l.Do(func() {
		t.remove()
		delete(t.l.trays, t.id)
	})
}

// traceTray, when set by a test, sees every callback before it is decoded.
var traceTray func(ev, id uint32, wp uintptr)

// onTray handles the notification-area callback: wParam is the icon id and
// the low word of lParam the mouse message or NIN_ notification.
func (l *Loop) onTray(wp, lp uintptr) {
	ev := uint32(lp & 0xFFFF)
	id := uint32(wp)
	if traceTray != nil {
		traceTray(ev, id, wp)
	}
	t := l.trays[id]
	if t == nil {
		return
	}
	pt := w32.GetCursorPos()
	x, y := int(pt.X), int(pt.Y)
	switch ev {
	case wmLButtonUp, w32.NIN_SELECT, w32.NIN_KEYSELECT:
		t.on(Event{Kind: TrayActivate, X: x, Y: y})
	case wmMButtonUp:
		t.on(Event{Kind: TraySecondary, X: x, Y: y})
	case wmRButtonUp, wmContextMenu:
		t.popup(x, y)
	case w32.NIN_BALLOONUSERCLICK:
		t.on(Event{Kind: BalloonClicked, ID: t.balloon})
		t.balloon = ""
	case w32.NIN_BALLOONTIMEOUT:
		if t.balloon != "" {
			t.on(Event{Kind: BalloonClosed, ID: t.balloon})
			t.balloon = ""
		}
	}
}

// popup shows the context menu at the anchor and reports the choice. The
// window must be the foreground one, or the menu would not close when the
// user clicks elsewhere
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-trackpopupmenu, Remarks).
func (t *Tray) popup(x, y int) {
	if t.menu == nil || t.l.tracking {
		return
	}
	m := t.menu.m
	t.l.tracking = true
	w32.SetForegroundWindow(t.l.hwnd)
	cmd := w32.TrackPopupMenuEx(m.Handle, w32.TPM_RIGHTBUTTON|w32.TPM_RETURNCMD|w32.TPM_BOTTOMALIGN, int32(x), int32(y), t.l.hwnd)
	w32.PostMessage(t.l.hwnd, w32.WM_NULL, 0, 0)
	t.l.tracking = false
	if cmd != 0 {
		if id, ok := m.Commands[cmd]; ok {
			t.on(Event{Kind: TrayMenuItem, ID: id})
		}
	}
}

// iconFromImages builds an icon from the image nearest to size, scaled to it.
func iconFromImages(imgs []image.Image, size int) uintptr {
	best := imgs[0]
	bd := 1 << 30
	for _, im := range imgs {
		b := im.Bounds()
		d := abs(b.Dx() - size)
		if d < bd {
			best, bd = im, d
		}
	}
	b := best.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 || b.Dx() > 1024 || b.Dy() > 1024 {
		return 0
	}
	bgra := make([]byte, size*size*4)
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			sx0, sx1 := b.Min.X+x*b.Dx()/size, b.Min.X+(x+1)*b.Dx()/size
			sy0, sy1 := b.Min.Y+y*b.Dy()/size, b.Min.Y+(y+1)*b.Dy()/size
			if sx1 <= sx0 {
				sx1 = sx0 + 1
			}
			if sy1 <= sy0 {
				sy1 = sy0 + 1
			}
			var r, g, bl, a, n uint64
			for yy := sy0; yy < sy1; yy++ {
				for xx := sx0; xx < sx1; xx++ {
					pr, pg, pb, pa := best.At(xx, yy).RGBA() // premultiplied, 16 bits
					r, g, bl, a, n = r+uint64(pr), g+uint64(pg), bl+uint64(pb), a+uint64(pa), n+1
				}
			}
			o := (y*size + x) * 4
			if a == 0 {
				continue
			}
			// Straight alpha for the icon: undo the premultiplication.
			bgra[o+0] = byte(bl * 255 / a)
			bgra[o+1] = byte(g * 255 / a)
			bgra[o+2] = byte(r * 255 / a)
			bgra[o+3] = byte(a / n >> 8)
		}
	}
	h, err := w32.CreateIcon(size, size, bgra)
	if err != nil {
		return 0
	}
	return h
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
