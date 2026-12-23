// Package oneplatform opens native windows and delivers their input.
//
// A program creates an [App], which connects to the window system (Wayland or
// X11 on Linux), opens windows with [App.NewWindow], and pumps events:
//
//	err := oneplatform.Run(func(app *oneplatform.App) error {
//		win, err := app.NewWindow(oneplatform.WithTitle("Hello"), oneplatform.WithSize(640, 480))
//		if err != nil {
//			return err
//		}
//		for ev := range app.Events(context.Background()) {
//			switch ev.(type) {
//			case event.CloseRequested:
//				return win.Close()
//			case event.QuitRequested: // Cmd-Q, or the session is ending
//				return nil
//			}
//		}
//		return app.Err()
//	})
//
// # Threading
//
// An App and its windows are used from one goroutine, the one that pumps
// events. [Run] locks that goroutine to its operating-system thread, which
// AppKit and Win32 require. Only [App.Post] and [App.Wake] may be called
// from another goroutine: Post hands a function to the app's goroutine, Wake
// only ends a wait.
//
// # Requests and refusals
//
// A request the window system may ignore, such as [Window.Maximize],
// [Window.Minimize], [Window.SetCursorLocked] or [Window.StartMove], returns
// nothing; where a system may be unable to do it at all there is a CanX method
// to ask first. A request that is impossible returns an error matching
// [errors.ErrUnsupported].
//
// # Changes from the system
//
// What a user does to something a program put up (a tray icon, a hotkey, a
// notification) arrives on a channel of that thing. A watcher of the state of
// the system (power, location, speech, appearance, spelling) calls a function,
// on a goroutine of its own. Either way, [App.Post] brings it back to the
// app's goroutine.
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
