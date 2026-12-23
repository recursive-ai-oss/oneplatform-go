package appearance

import (
	"context"
	"syscall/js"
)

// queries are those whose changes can change Settings.
var queries = []string{queryDark, queryLight, queryMoreContrast, queryLessContrast, queryOpaque, queryStill,
	queryForced, queryFine, queryCoarse, queryAnyFine, queryAnyCoarse}

// Watcher follows the page's preferences until it is closed. Its methods must
// be called from the program's own goroutines.
type Watcher struct {
	page     domPage
	settings Settings
	lists    []js.Value
	changed  js.Func
}

// Watch reads the page's media queries and calls onChange, if not nil, each
// time one of them changes the settings. onChange runs in the page's event
// callback and must not block. The text size is read along with the queries but
// its own changes are not announced. Outside a page it returns an error
// matching [ErrUnsupported].
func Watch(ctx context.Context, onChange func(Settings)) (*Watcher, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	g := js.Global()
	if g.Get("matchMedia").Type() != js.TypeFunction || !g.Get("document").Truthy() {
		return nil, ErrUnsupported
	}
	w := &Watcher{page: domPage{g}}
	w.settings = pageSettings(w.page)
	w.changed = js.FuncOf(func(js.Value, []js.Value) any {
		if s := pageSettings(w.page); s != w.settings {
			w.settings = s
			if onChange != nil {
				onChange(s)
			}
		}
		return nil
	})
	for _, q := range queries {
		list := g.Call("matchMedia", q)
		list.Call("addEventListener", "change", w.changed)
		w.lists = append(w.lists, list)
	}
	return w, nil
}

// Settings returns the preferences as last read.
func (w *Watcher) Settings() Settings { return w.settings }

// Close stops watching. It is safe to call more than once.
func (w *Watcher) Close() error {
	if w.lists == nil {
		return nil
	}
	for _, list := range w.lists {
		list.Call("removeEventListener", "change", w.changed)
	}
	w.lists = nil
	w.changed.Release()
	return nil
}

type domPage struct{ global js.Value }

func (p domPage) matches(q string) bool {
	return p.global.Call("matchMedia", q).Get("matches").Bool()
}

func (p domPage) rootFontSize() float64 {
	root := p.global.Get("document").Get("documentElement")
	size := p.global.Call("getComputedStyle", root).Get("fontSize")
	return p.global.Call("parseFloat", size).Float()
}

// systemColor resolves a system colour keyword on an element of its own.
func (p domPage) systemColor(name string) string {
	if !p.global.Get("CSS").Truthy() || !p.global.Get("CSS").Call("supports", "color", name).Bool() {
		return ""
	}
	doc := p.global.Get("document")
	el := doc.Call("createElement", "span")
	// A forced theme replaces the colours of elements that do not opt out.
	el.Get("style").Set("forcedColorAdjust", "none")
	el.Get("style").Set("color", name)
	doc.Get("documentElement").Call("appendChild", el)
	defer el.Call("remove")
	return p.global.Call("getComputedStyle", el).Get("color").String()
}
