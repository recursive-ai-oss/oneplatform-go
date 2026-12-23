# Drag and drop

## Taking drops

A window refuses drops until you turn them on.

```go
package app

import (
	"log"

	"recursiveai.org/go/oneplatform"
	"recursiveai.org/go/oneplatform/event"
)

// acceptFiles lets files be dropped on the window. Call it once, then pass
// every event to handleDrop.
func acceptFiles(win *oneplatform.Window) error {
	return win.SetAcceptDrops(true)
}

func handleDrop(ev event.Event, open func(path string)) {
	switch e := ev.(type) {
	case event.DragEnter:
		if e.Offer.HasFiles() {
			e.Offer.Accept(event.DragCopy)
		}
	case event.Drop:
		files, err := e.Offer.Files()
		if err != nil {
			log.Print(err)
			e.Offer.Finish(event.DragNone)
			return
		}
		for _, f := range files {
			open(f)
		}
		e.Offer.Finish(event.DragCopy)
	}
}
```

Answer on `DragEnter`, and again on `DragOver` if the answer depends on the position. Read the data after `Drop` and call `Finish` at once: Windows and macOS keep the source waiting, and a drop finished late is never reported as a move. The paths and text come from another program; treat them as untrusted.

## Starting a drag

Call `StartDrag` on the pointer move that decides a drag has begun, while the button is down.

```go
package app

import (
	"recursiveai.org/go/oneplatform"
	"recursiveai.org/go/oneplatform/event"
)

func dragFile(win *oneplatform.Window, path string) error {
	return win.StartDrag(oneplatform.DragData{Files: []string{path}}, event.DragCopy|event.DragMove)
}
```

One `event.DragDone` says what happened. After `DragMove`, remove your original.

## Systems

| | Wayland | X11 | Windows | macOS | Browser |
|---|---|---|---|---|---|
| Take drops | yes | yes | yes | yes | text, HTML and links; never files |
| Start a drag | yes | yes | yes | yes | no |
| Drag picture | yes | no | no | yes | no |

Wayland has no link action. On macOS `CancelDrag` cannot take a drag back before the button is let go.
