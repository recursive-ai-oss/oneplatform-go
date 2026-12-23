//go:build darwin && !ios && (amd64 || arm64)

package shell

// The recent documents of macOS are the application's own list, kept by
// NSDocumentController
// (https://developer.apple.com/documentation/appkit/nsdocumentcontroller).

import (
	"context"

	macwin "recursiveai.org/go/oneplatform/internal/darwin"
	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
)

type documentController struct{}

func init() { osRecent = documentController{} }

func (documentController) add(path string) error {
	return onDocumentController(func(c ns.ID) {
		url := ns.Send(ns.Class("NSURL"), "fileURLWithPath:", ns.String(path))
		ns.Send(c, "noteNewRecentDocumentURL:", url)
	})
}

func (documentController) clear() error {
	return onDocumentController(func(c ns.ID) { ns.Send(c, "clearRecentDocuments:", 0) })
}

// onDocumentController runs fn on the main thread, where AppKit's document
// controller belongs.
func onDocumentController(fn func(ns.ID)) error {
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	found := false
	err := macwin.OnMain(ctx, func() {
		if c := ns.ID(ns.Send(ns.Class("NSDocumentController"), "sharedDocumentController")); c != 0 {
			found = true
			fn(c)
		}
	})
	if err != nil || !found {
		return &UnavailableError{Service: "Recent documents", Requirement: "the main run loop of a macOS program", Err: err}
	}
	return nil
}
