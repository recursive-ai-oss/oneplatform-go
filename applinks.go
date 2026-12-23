package oneplatform

import (
	"path/filepath"
	"strings"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/applink"
)

// WithURLSchemes names the URL schemes the program handles. Links with one of
// them among this launch's arguments, or among the arguments given to
// [App.DeliverArgs], arrive as [event.URLOpened].
func WithURLSchemes(schemes ...string) Option {
	return func(c *appConfig) { c.schemes = append(c.schemes, schemes...) }
}

// WithOpenDocuments makes arguments that name existing files, at launch and in
// [App.DeliverArgs], arrive as [event.DocumentOpened].
func WithOpenDocuments(on bool) Option { return func(c *appConfig) { c.documents = on } }

// DeliverURL queues an [event.URLOpened], for a link another route brought (a
// single-instance handover); it opens nothing, which shell.Desktop.OpenURL does.
// It reports false, and queues nothing, for text that is not a link: longer than 8192 bytes, holding a control character or
// with no scheme. Like every method of App it is called from the app's
// goroutine.
func (a *App) DeliverURL(link string) bool {
	if _, ok := applink.Scheme(link); !ok || a.closed {
		return false
	}
	a.deliver(event.URLOpened{URL: link})
	return true
}

// DeliverDocument queues an [event.DocumentOpened] for an existing file, given as
// a path or a file: URL. It reports whether there was such a file.
func (a *App) DeliverDocument(name string) bool {
	path, ok := applink.DocumentPath(name)
	if !ok || a.closed {
		return false
	}
	a.deliver(event.DocumentOpened{Path: path, Name: filepath.Base(path)})
	return true
}

// DeliverArgs queues the links and documents among a command line's arguments, as
// [WithURLSchemes] and [WithOpenDocuments] allow, and returns how many it
// queued. Use it for the arguments a later launch handed over.
func (a *App) DeliverArgs(args []string) int {
	n := 0
	seen := map[string]bool{}
	for _, arg := range args {
		if len(applink.InArgs([]string{arg}, a.cfg.schemes)) > 0 {
			if a.DeliverURL(arg) {
				n++
			}
			continue
		}
		if !a.cfg.documents || strings.HasPrefix(arg, "-") {
			continue
		}
		if p, ok := applink.DocumentPath(arg); ok && !seen[p] {
			seen[p] = true
			if a.DeliverDocument(p) {
				n++
			}
		}
	}
	return n
}
