# D-Bus

Package `dbus` is the client the Linux services use, for calls they do not wrap.

```go
package main

import (
	"context"
	"fmt"
	"log"

	"recursiveai.org/go/oneplatform/dbus"
)

func main() {
	ctx := context.Background()
	conn, err := dbus.DialSession(ctx)
	if err != nil {
		log.Fatal(err)
	}
	defer conn.Close()

	bus := conn.Object("org.freedesktop.DBus", "/org/freedesktop/DBus")
	reply, err := bus.Call(ctx, "org.freedesktop.DBus.ListNames")
	if err != nil {
		log.Fatal(err)
	}
	var names []string
	if err := reply.Store(&names); err != nil {
		log.Fatal(err)
	}
	fmt.Println(names)
}
```

`Subscribe` receives signals, `Export` serves your own objects, `RequestName` claims a bus name, and `DialSystem` reaches the system bus. Messages over 32 MiB are refused (`WithMaxMessageSize`).

The package builds everywhere; there is a session bus only where the desktop provides one.
