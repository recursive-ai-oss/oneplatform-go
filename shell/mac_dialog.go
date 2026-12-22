//go:build darwin && !ios && (amd64 || arm64)

package shell

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	macwin "recursiveai.org/go/oneplatform/internal/darwin"
	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
)

// ParentCocoa is the [FileDialog.ParentWindow] of a window of this program on
// macOS, from its native handle: the panel is then a sheet on that window.
func ParentCocoa(window uint64) string { return "cocoa:" + strconv.FormatUint(window, 16) }

type panelKind uint8

const (
	openPanel panelKind = iota
	folderPanel
	savePanel
)

type panelResult struct {
	sel Selection
	err error
}

type panel struct {
	d    *MacDesktop
	obj  ns.ID
	kind panelKind
	done chan panelResult // holds one
}

// The panel on screen and the one completion block every panel uses. Main
// thread only.
var (
	activePanel *panel
	panelBlock  uintptr
)

const maxChosen = 1 << 16

func (p *panel) finish(response uintptr) {
	if activePanel != p {
		return
	}
	r := panelResult{err: ErrCancelled}
	if response == 1 { // NSModalResponseOK
		r.err = nil
		var urls []ns.ID
		if p.kind == savePanel {
			urls = []ns.ID{ns.Send(p.obj, "URL")}
		} else {
			list := ns.Send(p.obj, "URLs")
			for i := range min(ns.Send(list, "count"), maxChosen) {
				urls = append(urls, ns.Send(list, "objectAtIndex:", i))
			}
		}
		for _, u := range urls {
			if uri, err := ns.GoString(ns.Send(u, "absoluteString"), 32<<10); err == nil && uri != "" {
				r.sel.URIs = append(r.sel.URIs, uri)
			}
			if path, err := ns.GoString(ns.Send(u, "path"), 32<<10); err == nil && path != "" {
				r.sel.Paths = append(r.sel.Paths, path)
			}
		}
	}
	activePanel, p.d.panel = nil, nil
	ns.Release(p.obj)
	p.done <- r
}

// end closes the panel as its accept or cancel button would.
func (p *panel) end(accept bool) {
	sel := "cancel:"
	if accept {
		sel = "ok:"
	}
	ns.Send(p.obj, sel, 0)
}

// contentTypes returns the UTType of every pattern and media type of the
// filters, the filter at first leading.
func contentTypes(filters []FileFilter, first int) ([]ns.ID, error) {
	ordered := filters
	if first > 0 && first < len(filters) {
		ordered = append([]FileFilter{filters[first]}, filters...)
	}
	var out []ns.ID
	seen := map[ns.ID]bool{}
	add := func(t ns.ID) {
		if t != 0 && !seen[t] && len(out) < 256 {
			seen[t] = true
			out = append(out, t)
		}
	}
	everything := false
	for _, f := range ordered {
		for _, g := range f.Globs {
			if g == "*" || g == "*.*" {
				everything = true
				continue
			}
			add(ns.Send(ns.Class("UTType"), "typeWithFilenameExtension:", ns.String(strings.TrimPrefix(g, "*."))))
		}
		for _, m := range f.MIMETypes {
			add(ns.Send(ns.Class("UTType"), "typeWithMIMEType:", ns.String(m)))
		}
	}
	if everything {
		return nil, nil // a filter for every file lifts the restriction
	}
	return out, nil
}

// checkGlobs rejects patterns a panel cannot honour: macOS filters by file
// type, so a pattern is "*" or "*." and an extension.
func checkGlobs(filters []FileFilter) error {
	for _, f := range filters {
		for _, g := range f.Globs {
			if g == "*" || g == "*.*" {
				continue
			}
			ext, ok := strings.CutPrefix(g, "*.")
			if !ok || ext == "" || strings.ContainsAny(ext, "*?[]/\x00") {
				return fmt.Errorf("%w: pattern %q is not of the form *.ext", ErrInvalidFilter, g)
			}
		}
	}
	return nil
}

func (d *MacDesktop) show(kind panelKind, dlg FileDialog, p *panel) error {
	if activePanel != nil {
		return macUnavailable("macOS file panel", "no other panel open: there is one at a time", nil)
	}
	if panelBlock == 0 {
		b, err := ns.NewBlock(func(c *ns.Call) {
			if activePanel != nil {
				activePanel.finish(c.Arg(0))
			}
		})
		if err != nil {
			return err
		}
		panelBlock = b
	}
	if err := ns.LoadFramework("UniformTypeIdentifiers"); err != nil {
		return err
	}
	types, err := contentTypes(dlg.Filters, dlg.CurrentFilter)
	if err != nil {
		return err
	}
	class, ctor := "NSOpenPanel", "openPanel"
	if kind == savePanel {
		class, ctor = "NSSavePanel", "savePanel"
	}
	o := ns.Send(ns.Class(class), ctor)
	if o == 0 {
		return macUnavailable("macOS file panel", "a window server session", nil)
	}
	p.obj, p.kind = ns.Retain(o), kind
	if dlg.Title != "" {
		ns.Send(o, "setTitle:", ns.String(dlg.Title))
		// A sheet or a modern panel has no title bar; the message is shown.
		ns.Send(o, "setMessage:", ns.String(dlg.Title))
	}
	if dlg.AcceptLabel != "" {
		ns.Send(o, "setPrompt:", ns.String(dlg.AcceptLabel))
	}
	if dlg.StartDir != "" {
		ns.Send(o, "setDirectoryURL:", ns.Send(ns.Class("NSURL"), "fileURLWithPath:", ns.String(dlg.StartDir)))
	}
	if len(types) > 0 && kind != folderPanel {
		ns.Send(o, "setAllowedContentTypes:", ns.Array(types...))
	}
	switch kind {
	case savePanel:
		if dlg.FileName != "" {
			ns.Send(o, "setNameFieldStringValue:", ns.String(dlg.FileName))
		}
	default:
		var files, dirs, many uintptr = 1, 0, 0
		if kind == folderPanel {
			files, dirs = 0, 1
		}
		if dlg.Multiple {
			many = 1
		}
		ns.Send(o, "setCanChooseFiles:", files)
		ns.Send(o, "setCanChooseDirectories:", dirs)
		ns.Send(o, "setAllowsMultipleSelection:", many)
	}
	var parent ns.ID
	if h, ok := strings.CutPrefix(dlg.ParentWindow, "cocoa:"); ok {
		if n, err := strconv.ParseUint(h, 16, 64); err == nil {
			parent = macwin.NSWindow(n)
		}
	}
	activePanel, d.panel = p, p
	ns.Send(ns.Send(ns.Class("NSApplication"), "sharedApplication"), "activateIgnoringOtherApps:", 1)
	if parent != 0 {
		ns.Send(o, "beginSheetModalForWindow:completionHandler:", parent, panelBlock)
	} else {
		ns.Send(o, "beginWithCompletionHandler:", panelBlock)
	}
	return nil
}

// turnLoop dispatches one AppKit event, waiting briefly for it, so that a
// blocking call made on the main thread keeps the application alive.
func turnLoop() {
	ns.Pool(func() {
		app := ns.Send(ns.Class("NSApplication"), "sharedApplication")
		until := ns.SendF(ns.Class("NSDate"), "dateWithTimeIntervalSinceNow:", nil, 0.02)
		mode := ns.Constant("NSDefaultRunLoopMode")
		if ev := ns.Send(app, "nextEventMatchingMask:untilDate:inMode:dequeue:", ^uintptr(0), until, mode, 1); ev != 0 {
			ns.Send(app, "sendEvent:", ev)
		}
	})
}

func (d *MacDesktop) dialog(ctx context.Context, kind panelKind, dlg FileDialog) (Selection, error) {
	if err := checkGlobs(dlg.Filters); err != nil {
		return Selection{}, err
	}
	p := &panel{d: d, done: make(chan panelResult, 1)}
	onMain := ns.Load() == nil && ns.IsMainThread()
	var failed error
	err := d.do(ctx, func() { failed = d.show(kind, dlg, p) })
	if err == nil {
		err = failed
	}
	if err != nil {
		return Selection{}, err
	}
	for {
		if onMain {
			turnLoop()
			select {
			case r := <-p.done:
				return r.sel, r.err
			default:
				if ctx.Err() == nil {
					continue
				}
			}
		} else {
			select {
			case r := <-p.done:
				return r.sel, r.err
			case <-ctx.Done():
			}
		}
		c, cancel := context.WithTimeout(context.Background(), callTimeout)
		defer cancel()
		_ = macwin.OnMain(c, func() {
			if activePanel == p {
				p.end(false)
				p.finish(0) // in case the panel does not answer at once
			}
		})
		return Selection{}, ctx.Err()
	}
}

// OpenFile shows the open panel (NSOpenPanel) and returns the chosen files.
// Filters restrict by type: their Globs must have the form "*.ext" (else
// [ErrInvalidFilter]) and their MIMETypes are honoured; the panel has no
// filter menu, so all of them apply together. ParentWindow is [ParentCocoa]
// of a window to hang the panel from as a sheet; without one the panel stands
// alone. [ErrCancelled] reports a dismissed panel; ending ctx closes it.
// There is one panel at a time. The call blocks until the panel closes: on the
// main thread it keeps dispatching events meanwhile, elsewhere the program
// must be pumping them. [FileDialog.Modeless] is ignored.
func (d *MacDesktop) OpenFile(ctx context.Context, dlg FileDialog) (Selection, error) {
	return d.dialog(ctx, openPanel, dlg)
}

// OpenFolder shows the open panel choosing folders.
func (d *MacDesktop) OpenFolder(ctx context.Context, dlg FileDialog) (Selection, error) {
	return d.dialog(ctx, folderPanel, dlg)
}

// SaveFile shows the save panel (NSSavePanel), which asks before replacing a
// file. FileName is the suggested name.
func (d *MacDesktop) SaveFile(ctx context.Context, dlg FileDialog) (Selection, error) {
	return d.dialog(ctx, savePanel, dlg)
}

// PanelOpen reports whether a file panel is on screen.
func (d *MacDesktop) PanelOpen() bool {
	open := false
	_ = d.soon(func() { open = d.panel != nil })
	return open
}

// EndPanel closes the open panel as its accept or cancel button would, and
// reports whether there was one.
func (d *MacDesktop) EndPanel(accept bool) bool {
	ended := false
	_ = d.soon(func() {
		if d.panel != nil {
			ended = true
			d.panel.end(accept)
		}
	})
	return ended
}
