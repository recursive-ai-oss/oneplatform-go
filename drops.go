package oneplatform

import "recursiveai.org/go/oneplatform/internal/backend"

// SetAcceptDrops makes the window take what other programs drag onto it: files,
// text and links, posted as [event.DragEnter], [event.DragOver],
// [event.DragLeave] and [event.Drop]. It is off by default, so the system
// shows its "no drop" cursor. Turning it on returns [ErrUnsupported] where
// the library cannot receive drags: a Wayland compositor without a data
// device manager. In a browser the page takes drags over its canvas: text,
// HTML and links, never files, and an answer holds from the next move of the
// drag. On Windows and macOS the data can be read after the
// drop, not before, and the source is told what [DragOffer.Finish] was given,
// so call it promptly: Windows holds the drop for at most five seconds, and
// macOS needs it before [App.Wait] or the menu loop handler returns (see
// [App.SetMenuLoopHandler]). A drop not finished in time is never reported as
// a move.
func (w *Window) SetAcceptDrops(on bool) error {
	d, ok := w.impl.(backend.DropTarget)
	if !ok {
		if on {
			return ErrUnsupported
		}
		return nil
	}
	if err := d.SetAcceptDrops(on); err != nil {
		return err
	}
	w.acceptDrops = on
	if !on {
		w.endDrag()
	}
	return nil
}

// AcceptsDrops reports whether the window takes drops.
func (w *Window) AcceptsDrops() bool { return w.acceptDrops }
