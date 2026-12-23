# Running in a web page

A program built with `GOOS=js GOARCH=wasm` opens a window on a canvas through the same `oneplatform` API as on a desktop. The backend is chosen automatically (`oneplatform.BackendBrowser`).

```
GOOS=js GOARCH=wasm go build -o main.wasm .
cp "$(go env GOROOT)/lib/wasm/wasm_exec.js" .
```

```html
<canvas id="oneplatform-canvas" style="width:100vw;height:100vh"></canvas>
<script src="wasm_exec.js"></script>
<script>
  const go = new Go();
  WebAssembly.instantiateStreaming(fetch('main.wasm'), go.importObject).then(r => go.run(r.instance));
</script>
```

No other script is needed. The window is the canvas whose id is `oneplatform.WithDisplayName`, or `oneplatform-canvas`. A page has one window; a second `NewWindow` fails.

## What maps to what

| Library | Page |
|---|---|
| Window size, `Scale` | `innerWidth`/`innerHeight` in CSS pixels and `devicePixelRatio`; the canvas backing store is their product, kept in step on resize and zoom. Resizing clears a canvas, so redraw on `event.Resize`. |
| Pointer, touch, pen | Pointer Events on the canvas; touch contacts are numbered from 0. Positions are CSS pixels in the canvas. |
| Wheel | `wheel`, in notches (a notch is 100 pixels, one line, or ten lines for pages). |
| Keys | `KeyboardEvent.code` through `keys.FromDOMCode`. The browser's own action is cancelled except for Control/Meta shortcuts and printable keys while a text field is active. |
| Text and input methods | `Window.SetTextInput` places a hidden `<input>` at the area; `beforeinput` becomes `event.Text`, composition events become `event.Composition`. `Window.SetTextInputOptions` sets `inputmode`, `type`, `enterkeyhint` and `autocorrect`. |
| Clipboard | `navigator.clipboard.writeText` for writes (needs a user gesture); reads return the last written or pasted text, because the browser's read is asynchronous and prompts. Up to `browser.MaxClipboardText` (4 MiB). No primary selection. |
| Cursor, fullscreen, pointer lock | `style.cursor`, the Fullscreen API, the Pointer Lock API. The browser may refuse (it wants a user gesture): the window state follows its answer, and a refused lock is logged on the console. While locked, `event.RelativeMotion` replaces pointer moves. |
| Pixels | `Window.Present` converts to straight RGBA and calls `putImageData`, only for the damaged rectangles. A window opened with `oneplatform.SoftwareSurface` leaves the canvas to the program (WebGL, WebGPU through `browser.Canvas`) and `Present` returns `ErrUnsupported`. |
| Gamepads | `navigator.getGamepads()` polled every 250 ms while none is connected and every 16 ms while one is; never animation frames. A page script can install `globalThis.oneplatform.gamepads()` to replace the list. |
| Focus | window `focus`/`blur`. |
| Drops | `Window.SetAcceptDrops` takes text, HTML and links dragged onto the canvas, never files (a page is told no paths). The browser acts before the program sees an event, so an answer holds from the next move of the drag. A page starts no drags. |

Idle cost: no animation frame is requested unless `browser.StartFrames` runs, and the only timer is the gamepad poll.

## Only in a page

Package `browser` has what desktops do not. It exists on `js/wasm` only.

<!-- goos: js -->
```go
package main

import (
	"context"
	"log"

	"recursiveai.org/go/oneplatform/browser"
)

func main() {
	files := browser.Files()
	if err := files.Open(context.Background()); err != nil {
		log.Fatal(err)
	}
	if err := files.Write("settings", []byte("dark")); err != nil {
		log.Fatal(err)
	}
	browser.SetControlHandler(func(ctx context.Context, message string) (string, error) {
		return "got " + message, nil
	})
	select {}
}
```

- `Files` is a persistent byte store in IndexedDB; reads are synchronous, from memory.
- `DialWebSocket` opens a WebSocket.
- `StartFrames` and `StopFrames` run a function on each animation frame.
- `SetControlHandler` answers `globalThis.oneplatformControl(message)`, for development tools.
- `Canvas` gives the window's canvas for WebGL or WebGPU.
