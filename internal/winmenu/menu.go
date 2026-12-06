//go:build windows

// Package winmenu builds native Win32 menus from a neutral item tree. The
// tray's context menu and a window's menu bar share it.
package winmenu

import (
	"strings"

	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

// Item is one menu entry. Children make it a submenu.
type Item struct {
	// ID is what a choice reports; empty for separators and submenus.
	ID string
	// Label is the text with its & mnemonic marker; && is a literal &.
	Label string
	// Shortcut is shown right-aligned after a tab, for example "Ctrl+N".
	Shortcut string
	// Separator makes the entry a dividing line.
	Separator bool
	// Check shows a check mark when Checked.
	Check, Checked bool
	Disabled       bool
	Hidden         bool
	Children       []Item
}

// Menu is a built HMENU with the table that turns command ids back into item ids.
type Menu struct {
	// Handle is the HMENU; the caller owns it until Destroy.
	Handle uintptr
	// Commands maps a command id to the Item.ID it stands for.
	Commands map[uint32]string
	// Shortcuts lists the accelerators of enabled items.
	Shortcuts []Accelerator
}

// maxDepth and maxItems bound a tree an application hands over.
const (
	maxDepth = 16
	maxItems = 4096
)

// Build creates a popup menu (bar false) or a menu bar (bar true) from items;
// command ids start at first. In a bar, top-level items must be submenus.
func Build(items []Item, bar bool, first uint32) *Menu {
	m := &Menu{Commands: map[uint32]string{}}
	next := first
	count := 0
	var fill func(h uintptr, items []Item, depth int)
	fill = func(h uintptr, items []Item, depth int) {
		for _, it := range items {
			if it.Hidden || count >= maxItems {
				continue
			}
			count++
			switch {
			case it.Separator:
				w32.AppendMenu(h, w32.MF_SEPARATOR, 0, "")
			case len(it.Children) > 0 && depth < maxDepth:
				sub := w32.CreatePopupMenu()
				fill(sub, it.Children, depth+1)
				flags := uint32(w32.MF_POPUP)
				if it.Disabled {
					flags |= w32.MF_GRAYED
				}
				w32.AppendMenu(h, flags, sub, Label(it))
			default:
				id := next
				next++
				m.Commands[id] = it.ID
				flags := uint32(w32.MF_STRING)
				if it.Disabled {
					flags |= w32.MF_GRAYED
				}
				if it.Check && it.Checked {
					flags |= w32.MF_CHECKED
				}
				w32.AppendMenu(h, flags, uintptr(id), Label(it))
				if !it.Disabled && it.Shortcut != "" {
					if a, ok := ParseAccelerator(it.Shortcut); ok {
						a.ID = it.ID
						m.Shortcuts = append(m.Shortcuts, a)
					}
				}
			}
		}
	}
	if bar {
		m.Handle = w32.CreateMenuBar()
	} else {
		m.Handle = w32.CreatePopupMenu()
	}
	fill(m.Handle, items, 0)
	return m
}

// Label is the item text as the menu shows it: the label, then a tab and the
// shortcut hint.
func Label(it Item) string {
	if it.Shortcut == "" {
		return it.Label
	}
	return it.Label + "\t" + it.Shortcut
}

// Destroy frees the menu.
func (m *Menu) Destroy() {
	if m != nil && m.Handle != 0 {
		w32.DestroyMenu(m.Handle)
		m.Handle = 0
	}
}

// Accelerator is a key combination that runs a menu item.
type Accelerator struct {
	ID    string
	Ctrl  bool
	Alt   bool
	Shift bool
	VK    uint16
}

// ParseAccelerator reads "Ctrl+Shift+S" style text.
func ParseAccelerator(s string) (Accelerator, bool) {
	var a Accelerator
	parts := strings.Split(s, "+")
	for i, p := range parts {
		p = strings.TrimSpace(p)
		if i == len(parts)-1 {
			vk, ok := VirtualKey(p)
			if !ok {
				return a, false
			}
			a.VK = vk
			return a, true
		}
		switch strings.ToLower(p) {
		case "ctrl", "control":
			a.Ctrl = true
		case "alt":
			a.Alt = true
		case "shift":
			a.Shift = true
		default:
			return a, false
		}
	}
	return a, false
}

// VirtualKey maps a key name (a letter, a digit, F1 to F24 or a common named
// key) to its virtual-key code
// (https://learn.microsoft.com/windows/win32/inputdev/virtual-key-codes).
func VirtualKey(name string) (uint16, bool) {
	n := strings.ToLower(strings.TrimSpace(name))
	if len(n) == 1 {
		c := n[0]
		switch {
		case c >= 'a' && c <= 'z':
			return uint16(c - 'a' + 'A'), true
		case c >= '0' && c <= '9':
			return uint16(c), true
		}
		switch c {
		case ',':
			return 0xBC, true
		case '.':
			return 0xBE, true
		case '-':
			return 0xBD, true
		case '=', '+':
			return 0xBB, true
		case ';':
			return 0xBA, true
		case '/':
			return 0xBF, true
		case '`':
			return 0xC0, true
		case '[':
			return 0xDB, true
		case '\\':
			return 0xDC, true
		case ']':
			return 0xDD, true
		case '\'':
			return 0xDE, true
		case ' ':
			return 0x20, true
		}
		return 0, false
	}
	if n[0] == 'f' {
		v := 0
		for _, c := range n[1:] {
			if c < '0' || c > '9' {
				v = 0
				break
			}
			v = v*10 + int(c-'0')
		}
		if v >= 1 && v <= 24 {
			return uint16(0x70 + v - 1), true
		}
	}
	if vk, ok := namedKeys[n]; ok {
		return vk, true
	}
	return 0, false
}

var namedKeys = map[string]uint16{
	"space": 0x20, "return": 0x0D, "enter": 0x0D, "tab": 0x09, "escape": 0x1B, "esc": 0x1B,
	"backspace": 0x08, "delete": 0x2E, "del": 0x2E, "insert": 0x2D, "ins": 0x2D,
	"home": 0x24, "end": 0x23, "pageup": 0x21, "prior": 0x21, "page_up": 0x21,
	"pagedown": 0x22, "next": 0x22, "page_down": 0x22,
	"left": 0x25, "up": 0x26, "right": 0x27, "down": 0x28,
	"comma": 0xBC, "period": 0xBE, "minus": 0xBD, "plus": 0xBB, "equal": 0xBB,
	"print": 0x2C, "pause": 0x13,
}
