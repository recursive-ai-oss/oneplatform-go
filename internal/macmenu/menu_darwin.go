//go:build darwin && !ios && (amd64 || arm64)

package macmenu

import (
	"os"
	"path/filepath"

	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
)

// Item is one menu entry. Children make it a submenu.
type Item struct {
	// Label is the text, without mnemonic markers.
	Label string
	// Shortcut is a key equivalent such as "Ctrl+Shift+S", with Ctrl meaning
	// Command. One that cannot be read is left out.
	Shortcut string
	// Icon is the name of a system symbol or named image.
	Icon string
	// Separator makes the entry a dividing line.
	Separator bool
	// Check shows a check mark when Checked.
	Check, Checked bool
	Disabled       bool
	Hidden         bool
	Children       []Item
	// Do runs on the main thread when the item is chosen; nil for none.
	Do func()
}

// Bounds on a tree an application hands over.
const (
	maxDepth = 16
	maxItems = 4096
)

// Menu is a built NSMenu. The functions of this package are for the main
// thread.
type Menu struct {
	// ID is the NSMenu, owned by the Menu until Release.
	ID   ns.ID
	tags []uintptr
}

var (
	target  ns.ID
	actions = map[uintptr]func(){}
	nextTag uintptr
)

func menuTarget() ns.ID {
	if target == 0 {
		_, err := ns.NewClass("OnePlatformMenuTarget", "NSObject", nil, []ns.Method{
			{Sel: "choose:", Types: "v@:@", Do: func(c *ns.Call) {
				if fn := actions[ns.Send(c.Int(0), "tag")]; fn != nil {
					fn()
				}
			}},
		})
		if err != nil {
			return 0
		}
		target = ns.New("OnePlatformMenuTarget")
	}
	return target
}

func newNSMenu(title string) ns.ID {
	m := ns.Send(ns.Send(ns.Class("NSMenu"), "alloc"), "initWithTitle:", ns.String(title))
	// Enabled state is the program's, not worked out from the responder chain.
	ns.Send(m, "setAutoenablesItems:", 0)
	return m
}

func newNSItem(title, action string, equivalent string) ns.ID {
	var sel uintptr
	if action != "" {
		sel = ns.Sel(action)
	}
	return ns.Send(ns.Send(ns.Class("NSMenuItem"), "alloc"), "initWithTitle:action:keyEquivalent:",
		ns.String(title), sel, ns.String(equivalent))
}

func separator() ns.ID { return ns.Send(ns.Class("NSMenuItem"), "separatorItem") }

// Image returns a named system symbol or image, autoreleased, 0 if there is
// none.
func Image(name string) ns.ID {
	img := ns.Send(ns.Class("NSImage"), "imageWithSystemSymbolName:accessibilityDescription:", ns.String(name), 0)
	if img == 0 {
		img = ns.Send(ns.Class("NSImage"), "imageNamed:", ns.String(name))
	}
	return img
}

// Build creates a menu from items. Call inside an autorelease pool.
func Build(title string, items []Item) *Menu {
	m := &Menu{}
	count := 0
	m.ID = m.build(title, items, 0, &count)
	return m
}

func (m *Menu) build(title string, items []Item, depth int, count *int) ns.ID {
	menu := newNSMenu(title)
	for _, it := range items {
		if it.Hidden || *count >= maxItems {
			continue
		}
		*count++
		if it.Separator {
			ns.Send(menu, "addItem:", separator())
			continue
		}
		var chord Chord
		if it.Shortcut != "" && len(it.Children) == 0 {
			chord, _ = ParseChord(it.Shortcut, true)
		}
		action := ""
		if len(it.Children) == 0 {
			action = "choose:"
		}
		ni := newNSItem(it.Label, action, chord.Equivalent)
		if chord.Equivalent != "" {
			ns.Send(ni, "setKeyEquivalentModifierMask:", uintptr(chord.Mods.Cocoa()))
		}
		if len(it.Children) > 0 {
			if depth < maxDepth {
				sub := m.build(it.Label, it.Children, depth+1, count)
				ns.Send(ni, "setSubmenu:", sub)
				ns.Release(sub)
			}
		} else {
			nextTag++
			if it.Do != nil {
				actions[nextTag] = it.Do
				m.tags = append(m.tags, nextTag)
			}
			ns.Send(ni, "setTag:", nextTag)
			ns.Send(ni, "setTarget:", menuTarget())
		}
		if it.Check && it.Checked {
			ns.Send(ni, "setState:", 1) // NSControlStateValueOn
		}
		if it.Disabled {
			ns.Send(ni, "setEnabled:", 0)
		}
		if it.Icon != "" {
			if img := Image(it.Icon); img != 0 {
				ns.Send(ni, "setImage:", img)
			}
		}
		ns.Send(menu, "addItem:", ni)
		ns.Release(ni)
	}
	return menu
}

// Release gives up the menu and forgets its actions.
func (m *Menu) Release() {
	if m == nil {
		return
	}
	for _, t := range m.tags {
		delete(actions, t)
	}
	m.tags = nil
	ns.Release(m.ID)
	m.ID = 0
}

// Choose performs the enabled item at path, a label per level below menu, as a
// click would. It reports whether there is one.
func Choose(menu ns.ID, path []string) bool {
	for i, label := range path {
		n := int(ns.Send(menu, "indexOfItemWithTitle:", ns.String(label)))
		if menu == 0 || n < 0 {
			return false
		}
		item := ns.Send(menu, "itemAtIndex:", uintptr(n))
		if !ns.Bool(item, "isEnabled") {
			return false
		}
		if i == len(path)-1 {
			if ns.Send(item, "submenu") != 0 {
				return false
			}
			ns.Send(menu, "performActionForItemAtIndex:", uintptr(n))
			return true
		}
		menu = ns.Send(item, "submenu")
	}
	return false
}

// Read returns the entries of menu as they are now: label, shortcut, check
// mark, whether enabled and submenus. Do is nil.
func Read(menu ns.ID) []Item {
	count := 0
	return read(menu, 0, &count)
}

func read(menu ns.ID, depth int, count *int) []Item {
	var out []Item
	n := int(ns.Send(menu, "numberOfItems"))
	for i := 0; i < n && *count < maxItems; i++ {
		*count++
		item := ns.Send(menu, "itemAtIndex:", uintptr(i))
		if ns.Bool(item, "isSeparatorItem") {
			out = append(out, Item{Separator: true})
			continue
		}
		it := Item{Label: text(ns.Send(item, "title")), Disabled: !ns.Bool(item, "isEnabled"), Hidden: ns.Bool(item, "isHidden")}
		if ns.Send(item, "state") == 1 { // NSControlStateValueOn
			it.Check, it.Checked = true, true
		}
		if key := text(ns.Send(item, "keyEquivalent")); key != "" {
			it.Shortcut = Format(key, uint(ns.Send(item, "keyEquivalentModifierMask")))
		}
		if sub := ns.Send(item, "submenu"); sub != 0 && depth < maxDepth {
			it.Children = read(sub, depth+1, count)
			// A bar item's own title is empty when only its submenu has one.
			if it.Label == "" {
				it.Label = text(ns.Send(sub, "title"))
			}
		}
		out = append(out, it)
	}
	return out
}

func text(s ns.ID) string {
	v, err := ns.GoString(s, 1024)
	if err != nil {
		return ""
	}
	return v
}

// The application's menu bar: the application menu, then the menus of the
// window in front, or the program's own.
var (
	main    ns.ID
	current []*Menu // the menus after the application menu
	owner   any     // who set them
)

// AppName is the bundle's name, else the program's.
func AppName() string {
	info := ns.Send(ns.Send(ns.Class("NSBundle"), "mainBundle"), "objectForInfoDictionaryKey:", ns.String("CFBundleName"))
	if s, err := ns.GoString(info, 1024); err == nil && s != "" {
		return s
	}
	return filepath.Base(os.Args[0])
}

// EnsureMain installs the menu bar with the application menu (Hide, Enter
// Full Screen and Quit) unless it is there already. Quit sends
// terminate:, which the application delegate turns into a request to quit.
func EnsureMain() {
	if main != 0 {
		return
	}
	name := AppName()
	app := newNSMenu(name)
	add := func(title, action, equivalent string, mods Mods) {
		it := newNSItem(title, action, equivalent) // nil target: the application answers
		if mods != 0 {
			ns.Send(it, "setKeyEquivalentModifierMask:", uintptr(mods.Cocoa()))
		}
		ns.Send(app, "addItem:", it)
		ns.Release(it)
	}
	add("Hide "+name, "hide:", "h", Command)
	add("Enter Full Screen", "toggleFullScreen:", "f", Control|Command)
	ns.Send(app, "addItem:", separator())
	add("Quit "+name, "terminate:", "q", Command)

	main = newNSMenu("")
	top := newNSItem(name, "", "")
	ns.Send(top, "setSubmenu:", app)
	ns.Send(main, "addItem:", top)
	ns.Release(top)
	ns.Release(app)
	ns.Send(ns.Send(ns.Class("NSApplication"), "sharedApplication"), "setMainMenu:", main)
}

// MainMenu is the NSMenu of the menu bar, 0 before EnsureMain.
func MainMenu() ns.ID { return main }

// Owner is what was last given to SetMain.
func Owner() any { return owner }

// SetMain replaces the menus after the application menu. Each menu is an item
// whose Label is the title on the bar and whose Children are its entries. who
// identifies the caller to [Owner].
func SetMain(menus []Item, who any) {
	EnsureMain()
	for int(ns.Send(main, "numberOfItems")) > 1 {
		ns.Send(main, "removeItemAtIndex:", 1)
	}
	for _, m := range current {
		m.Release()
	}
	current = current[:0]
	owner = who
	for i, it := range menus {
		if i >= 64 || it.Hidden {
			continue
		}
		m := Build(it.Label, it.Children)
		top := newNSItem(it.Label, "", "")
		ns.Send(top, "setSubmenu:", m.ID)
		ns.Send(main, "addItem:", top)
		ns.Release(top)
		current = append(current, m)
	}
}
