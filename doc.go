// Package oneplatform opens native windows and delivers their input.
//
// A program creates an [App], which connects to the window system (Wayland or
// X11 on Linux), opens windows with [App.NewWindow], and pumps events:
//
//	err := oneplatform.Run(func(app *oneplatform.App) error {
//		win, err := app.NewWindow(oneplatform.Title("Hello"), oneplatform.Size(640, 480))
//		if err != nil {
//			return err
//		}
//		for ev := range app.Events(context.Background()) {
//			if _, ok := ev.(event.CloseRequested); ok {
//				return win.Close()
//			}
//		}
//		return nil
//	})
//
// # Threading
//
// An App and its windows are used from one goroutine, the one that pumps
// events. [Run] locks that goroutine to its operating-system thread, which
// AppKit and Win32 require. Only [App.Wake] may be called from another
// goroutine.
//
// # Coordinates
//
// Sizes, positions and event coordinates in a window's content area are
// logical pixels: physical pixels divided by [Window.Scale]. Pixels handed to
// [Window.Present] are physical, [Window.PixelSize] of them across.
//
// # Layers
//
// The package is the happy path. Backends for each window system live under
// internal; a program that needs raw handles takes them from
// [Window.NativeHandle].
package oneplatform
