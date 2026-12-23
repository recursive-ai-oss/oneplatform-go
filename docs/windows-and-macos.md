# Windows and macOS notes

## Windows

Build a program with a window as a GUI program, so that no console opens:

```
GOOS=windows GOARCH=amd64 go build -ldflags=-H=windowsgui .
```

```go
package main

import (
	"fmt"

	"recursiveai.org/go/oneplatform/windows"
)

func main() {
	windows.AttachParentConsole() // print to the terminal that started us
	fmt.Println("starting")
}
```

Package `windows` also has `AllowForeground`, for handing the right to come to the front to another process, and `PackageIdentity`. On other systems its functions report false, so portable code can call them.

DPI awareness is per monitor; sizes stay logical pixels.

## macOS

AppKit belongs to the main thread: call `oneplatform.Run` from `main`, and do not block that goroutine. A tray-only program uses `WithAccessoryApp(true)` to have no Dock icon.

Notifications, URL schemes, document types, location and login items need an application bundle with the matching `Info.plist` keys. Screen capture and input sending need permissions the user grants in System Settings. The Menu bar, Dock badge and `Ctrl` as Command are covered in [menus](menus.md).

A program built with `CGO_ENABLED=0` calls AppKit directly; no Xcode is needed to build it. Signing and notarising are up to you.

Package `macos` has `Setenv` and `Getenv`, which are the standard library's.
