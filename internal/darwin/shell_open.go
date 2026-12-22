//go:build darwin && !ios && (amd64 || arm64)

package darwin

import ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"

// Addresses and files the system asks the application to open (a link of a
// scheme the bundle declares, a document dropped on its icon).
const (
	maxOpenURLs = 1024
	maxOpenURL  = 32 << 10
)

var (
	openHandler func([]string)
	openPending []string // received before anyone asked
)

// SetOpenHandler delivers what the system asks to open to fn, on the main
// thread, beginning with what arrived before; nil stops delivery. Main thread
// only.
func SetOpenHandler(fn func(urls []string)) {
	openHandler = fn
	if fn != nil && len(openPending) > 0 {
		p := openPending
		openPending = nil
		fn(p)
	}
}

// openURLs handles -application:openURLs: with an NSArray of NSURL.
func openURLs(array ns.ID) {
	var urls []string
	n := min(ns.Send(array, "count"), maxOpenURLs)
	for i := uintptr(0); i < n; i++ {
		s, err := ns.GoString(ns.Send(ns.Send(array, "objectAtIndex:", i), "absoluteString"), maxOpenURL)
		if err == nil && s != "" {
			urls = append(urls, s)
		}
	}
	switch {
	case len(urls) == 0:
	case openHandler != nil:
		openHandler(urls)
	case len(openPending)+len(urls) <= maxOpenURLs:
		openPending = append(openPending, urls...)
	}
}

// NSWindow returns the NSWindow of the window whose surface is layer (the
// value of its native handle), 0 if there is none. Main thread only.
func NSWindow(layer uint64) ns.ID {
	if active != nil {
		for _, w := range active.wins {
			if uint64(w.layer) == layer {
				return w.win
			}
		}
	}
	return 0
}
