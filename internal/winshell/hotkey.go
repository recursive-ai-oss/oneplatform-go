//go:build windows

package winshell

import (
	"fmt"

	"recursiveai.org/go/oneplatform/internal/accel"
	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
	"recursiveai.org/go/oneplatform/internal/winmenu"
)

// Chord is a hotkey: modifiers from the MOD_ set and a virtual key.
type Chord struct {
	Mods uint32
	VK   uint16
}

type hotkey struct {
	id    string
	chord Chord
	on    func(Event)
	down  bool
	key   int
}

// timer is the id of the release poll of this hotkey.
func (h *hotkey) timer() int { return 1000 + h.key }

// ErrInUse is returned when another program holds the chord.
var ErrInUse = fmt.Errorf("winshell: the chord is in use by another program")

// BindHotkey registers a chord for the loop's window. Press and release
// arrive through on. A chord held by another program, or by this one, fails
// with ErrInUse. The returned handle releases it again.
func (l *Loop) BindHotkey(id string, c Chord, on func(Event)) (handle int, err error) {
	if !l.Do(func() {
		l.nextHK++
		key := l.nextHK
		// MOD_NOREPEAT: holding the chord reports one press, not a stream
		// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-registerhotkey).
		if e := w32.RegisterHotKey(l.hwnd, key, c.Mods|w32.MOD_NOREPEAT, uint32(c.VK)); e != nil {
			err = fmt.Errorf("%w: %v", ErrInUse, e)
			return
		}
		l.hotkeys[key] = &hotkey{id: id, chord: c, on: on, key: key}
		handle = key
	}) {
		return 0, ErrClosed
	}
	return handle, err
}

// UnbindHotkey releases a chord.
func (l *Loop) UnbindHotkey(handle int) {
	l.Do(func() {
		if hk := l.hotkeys[handle]; hk != nil {
			w32.UnregisterHotKey(l.hwnd, handle)
			w32.KillTimer(l.hwnd, uintptr(hk.timer()))
			delete(l.hotkeys, handle)
		}
	})
}

// PressHotkey runs a bound hotkey as if its WM_HOTKEY had arrived and reports
// whether id is bound.
func (l *Loop) PressHotkey(id string) (found bool) {
	l.Do(func() {
		for key, hk := range l.hotkeys {
			if hk.id == id {
				found = true
				l.onHotkey(key)
				return
			}
		}
	})
	return found
}

// onHotkey reports the press and starts polling for the release: the system
// sends no message when the chord's key goes up.
func (l *Loop) onHotkey(key int) {
	hk := l.hotkeys[key]
	if hk == nil || hk.down {
		return
	}
	hk.down = true
	w32.SetTimer(l.hwnd, uintptr(hk.timer()), 10)
	hk.on(Event{Kind: HotkeyPressed, ID: hk.id})
}

func (l *Loop) onTimer(id int) {
	hk := l.hotkeys[id-1000]
	if hk == nil || !hk.down {
		return
	}
	if w32.KeyDown(hk.chord.VK) {
		return
	}
	hk.down = false
	w32.KillTimer(l.hwnd, uintptr(hk.timer()))
	hk.on(Event{Kind: HotkeyReleased, ID: hk.id})
}

// ParseChord reads "CTRL+ALT+d": modifiers CTRL, ALT, SHIFT and LOGO (also
// WIN, SUPER, META) in any case, then one key name. It returns the chord and
// its description in the form "Ctrl+Alt+D".
func ParseChord(s string) (Chord, string, error) {
	var c Chord
	var names []string
	mods, key, ok := accel.Split(s)
	if !ok {
		return c, "", fmt.Errorf("winshell: unreadable chord %q", s)
	}
	for _, m := range mods {
		switch m {
		case accel.Ctrl:
			c.Mods |= w32.MOD_CONTROL
			names = append(names, "Ctrl")
		case accel.Alt:
			c.Mods |= w32.MOD_ALT
			names = append(names, "Alt")
		case accel.Shift:
			c.Mods |= w32.MOD_SHIFT
			names = append(names, "Shift")
		case accel.Super:
			c.Mods |= w32.MOD_WIN
			names = append(names, "Win")
		default:
			return c, "", fmt.Errorf("winshell: unknown modifier in %q", s)
		}
	}
	vk, ok := winmenu.VirtualKey(key)
	if !ok {
		return c, "", fmt.Errorf("winshell: unknown key %q", key)
	}
	c.VK = vk
	disp := key
	if len(key) == 1 {
		disp = upper(key)
	} else if len(key) > 1 {
		disp = upper(key[:1]) + lower(key[1:])
	}
	return c, joinPlus(append(names, disp)), nil
}

func lower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}

func upper(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'a' && c <= 'z' {
			b[i] = c - 32
		}
	}
	return string(b)
}

func joinPlus(p []string) string {
	s := ""
	for i, x := range p {
		if i > 0 {
			s += "+"
		}
		s += x
	}
	return s
}
