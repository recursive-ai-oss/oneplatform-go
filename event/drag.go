package event

import (
	"errors"
	"strings"
)

// DragAction is what dropping a drag would do; a source can allow several.
type DragAction uint8

// The actions of a drag.
const (
	// DragNone refuses the drag.
	DragNone DragAction = 0
	// DragCopy takes a copy of the data.
	DragCopy DragAction = 1 << (iota - 1)
	// DragMove takes the data; the source deletes its original.
	DragMove
	// DragLink refers to the data where it is. Wayland has no link action.
	DragLink
)

// String returns "none", or the names "copy", "move" and "link" joined with
// "|".
func (a DragAction) String() string {
	var n []string
	for i, s := range [...]string{"copy", "move", "link"} {
		if a&(1<<i) != 0 {
			n = append(n, s)
		}
	}
	if n == nil {
		return "none"
	}
	return strings.Join(n, "|")
}

// ErrDragData is returned when a drag does not offer the data asked for, or
// has already ended.
var ErrDragData = errors.New("event: the drag does not offer that data")

// DragOffer is what another program is dragging over a window. The drag is
// refused until [DragOffer.Accept] takes an action; answer on [DragEnter] and
// again on [DragOver] to follow the position. An offer ends with [DragLeave],
// [DragOffer.Finish], the next drag over the window or the window closing.
// Use it from the app's goroutine.
type DragOffer interface {
	// Formats lists the MIME types offered, such as "text/uri-list" and
	// "text/plain". The list is a copy and at most 256 long.
	Formats() []string
	// Allowed is the set of actions the source permits.
	Allowed() DragAction
	// Accept answers the drag with one of the allowed actions, or DragNone
	// to refuse it. An action the source does not permit refuses.
	Accept(DragAction)
	// Accepted is the last answer.
	Accepted() DragAction
	// Dropped reports whether the user has let go over the window.
	Dropped() bool
	// HasFiles reports whether a list of addresses is offered.
	HasFiles() bool
	// HasText reports whether plain text is offered.
	HasText() bool
	// HasHTML reports whether an HTML fragment is offered.
	HasHTML() bool
	// Data reads one format from the source, at most 64 MiB. Read after the
	// [Drop]; it can block while the source answers, for a few seconds at
	// most. The error matches [ErrDragData] for a format not offered.
	Data(mime string) ([]byte, error)
	// Files returns the local paths among the addresses dragged. Entries that
	// are malformed, or past the first 4096, are left out.
	Files() ([]string, error)
	// URLs returns the addresses dragged that are not local files.
	URLs() ([]string, error)
	// Text returns the plain text dragged.
	Text() (string, error)
	// HTML returns the HTML fragment dragged.
	HTML() (string, error)
	// Finish ends a dropped drag, telling the source what was done with the
	// data: a source told DragMove deletes its original. The data can't be
	// read afterwards.
	Finish(DragAction)
}

// DragEnter is a drag from another program arriving over a window that takes
// drops.
type DragEnter struct {
	Target
	X, Y  float32
	Offer DragOffer
}

// Kind returns "drag-enter".
func (DragEnter) Kind() string { return "drag-enter" }

// DragOver is a drag moving over the window.
type DragOver struct {
	Target
	X, Y  float32
	Offer DragOffer
}

// Kind returns "drag-over".
func (DragOver) Kind() string { return "drag-over" }

// DragLeave is a drag leaving the window, or cancelled, without a drop.
type DragLeave struct {
	Target
	Offer DragOffer
}

// Kind returns "drag-leave".
func (DragLeave) Kind() string { return "drag-leave" }

// Drop is the user letting go over the window after it accepted the drag.
// Read the data, then call [DragOffer.Finish] at once: see
// [recursiveai.org/go/oneplatform.Window.SetAcceptDrops] for the systems that
// keep the source waiting.
type Drop struct {
	Target
	X, Y  float32
	Offer DragOffer
}

// Kind returns "drop".
func (Drop) Kind() string { return "drop" }

// DragDone ends a drag the program started from a window. Action is what the
// target did with the data, or DragNone when the drag was cancelled or dropped
// where nothing takes it; after DragMove the program removes its original. The
// window gets a release for every button it saw held, before this event: the
// system keeps the real one.
type DragDone struct {
	Target
	Action DragAction
}

// Kind returns "drag-done".
func (DragDone) Kind() string { return "drag-done" }
