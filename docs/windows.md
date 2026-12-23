# Windows

```go
package main

import (
	"context"
	"log"

	"recursiveai.org/go/oneplatform"
	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/placement"
)

func main() {
	saved := "" // read this from your settings file
	err := oneplatform.Run(func(app *oneplatform.App) error {
		opts := []oneplatform.WindowOption{
			oneplatform.WithTitle("Notes"),
			oneplatform.WithAppID("org.example.Notes"),
			oneplatform.WithSize(800, 600),
			oneplatform.WithMinSize(400, 300),
		}
		if p, err := placement.ParseWindow(saved); err == nil {
			opts = append(opts, oneplatform.WithPlacement(p))
		}
		win, err := app.NewWindow(opts...)
		if err != nil {
			return err
		}
		for ev := range app.Events(context.Background()) {
			switch ev.(type) {
			case event.Resize:
				if err := win.FillSolid(0xfff4f4f4); err != nil {
					return err
				}
			case event.CloseRequested, event.QuitRequested:
				saved = win.Placement().Format() // write this to your settings file
				return win.Close()
			}
		}
		return app.Err()
	})
	if err != nil {
		log.Fatal(err)
	}
}
```

Windows are decorated, movable and resizable unless you say otherwise. On Wayland the compositor draws the frame where it offers to (`xdg-decoration`); elsewhere on Wayland the library draws one.

Draw on every `event.Resize`, the first included: a new window shows nothing until you do.

## Requests and refusals

A window system may ignore or refuse a request. Calls such as `Maximize`, `Minimize`, `Resize` and `StartMove` return nothing: watch `event.StateChanged` and `event.Resize` for the answer. Where a system cannot do something at all, a `CanX` method says so (`CanPlace`, `CanMinimize`, `CanHide`, `CanKeepAbove`, `CanLockCursor`), and calls that return an error match `errors.ErrUnsupported`.

- Wayland does not let a program place its windows or learn where they are: `MoveTo` fails and `Position` is 0, 0. A saved placement restores the size and state only.
- `Activate` brings a window forward. Systems that guard focus answer `*ActivationUnavailableError`.

## Screens and scale

`App.Displays` lists the monitors and `App.WorkAreas` their usable areas. `Window.Scale` is physical pixels per logical pixel; it can change while the program runs (`event.ScaleChanged`). `WithPixelSize` asks for an exact size in physical pixels.

## Dialogs and popups

`WithDialogParent(win)` opens a window that stays above its parent and closes with it, on Windows centred over it unless a placement is given. A popup is placed against a parent and flips or slides to stay on screen:

```go
package app

import (
	"recursiveai.org/go/oneplatform"
	"recursiveai.org/go/oneplatform/placement"
)

func openSuggestions(a *oneplatform.App, parent *oneplatform.Window, field placement.Rect) (*oneplatform.Window, error) {
	return a.NewPopup(parent, oneplatform.Popup{
		Width: 240, Height: 160,
		AnchorRect: field, // in the parent's content, logical pixels
		Adjust:     placement.FlipY | placement.SlideX,
		Grab:       true, // a click outside the program dismisses it
	})
}
```

## Overlays, on top, transparent

```go
package app

import "recursiveai.org/go/oneplatform"

// openPanel opens a panel along the top of the screen.
func openPanel(a *oneplatform.App) (*oneplatform.Window, error) {
	return a.NewWindow(
		oneplatform.WithSize(600, 32),
		oneplatform.WithOverlay(oneplatform.Overlay{
			Anchors:            oneplatform.AnchorTop,
			ExclusiveZone:      32,
			FallbackToToplevel: true,
		}),
	)
}

// openBadge opens a small see-through window that stays above others where the
// system allows it.
func openBadge(a *oneplatform.App) (*oneplatform.Window, error) {
	w, err := a.NewWindow(
		oneplatform.WithSize(120, 120),
		oneplatform.WithTransparent(true),
		oneplatform.WithDecorations(oneplatform.DecorationsNone),
	)
	if err != nil {
		return nil, err
	}
	if w.CanKeepAbove() {
		err = w.SetKeepAbove(true)
	}
	return w, err
}
```

- Overlays use `wlr-layer-shell` on Wayland. A compositor without it answers `ErrOverlayUnavailable` unless you set `FallbackToToplevel`.
- `Overlay.ClickThrough`, or `Window.SetClickThrough`, lets the pointer reach the window beneath.
- Keep-above: xdg-shell has no request for it. On KWin the library uses KWin's scripting interface, for windows with your app ID only. Other Wayland compositors and the browser refuse.
- Transparency takes premultiplied pixels. X11 needs a compositing manager. On Windows a transparent window has no system frame, and only `Present` draws it.

## More

`SetFullscreen`, `SetSizeLimits`, `SetIcon` (or `WithIcons`), `Hide` and `Show`, `StartMove` and `StartResize` for your own frame, `ShowWindowMenu`, and several windows per app (`App.Windows`). The arithmetic behind popups and saved placements is in package `placement`, usable on its own.
