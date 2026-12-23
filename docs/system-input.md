# Sending input to other programs

Package `sysinput` moves the pointer and types for the whole desktop: remote control, automation and test drivers.

```go
package main

import (
	"context"
	"log"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/sysinput"
)

func main() {
	ctx := context.Background()
	in, err := sysinput.Open(ctx)
	if err != nil {
		log.Fatal(err)
	}
	defer in.Close()
	if err := in.ClickAt(ctx, 200, 100, event.ButtonLeft); err != nil {
		log.Fatal(err)
	}
	if err := in.TypeText(ctx, "hello"); err != nil {
		log.Fatal(err)
	}
}
```

| System | How | Needs |
|---|---|---|
| X11 | XTEST | the extension on the server |
| Wayland | RemoteDesktop portal | the user's consent |
| Windows | `SendInput` | |
| macOS | Quartz events | the Accessibility permission |
| Browser | none | |

A missing service or permission is an error, never a silent no-op. To drive your own program's windows, use the [injector](testing.md), which needs none of this.
