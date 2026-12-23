//go:build linux

package wayland_test

import (
	"context"
	"fmt"
	"log"

	"recursiveai.org/go/oneplatform/internal/wayland"
)

func ExampleFixed() {
	f := wayland.FixedFromFloat(12.5)
	fmt.Println(f.Float64(), f.Int(), int32(f))
	// Output: 12.5 12 3200
}

// Connect, list the globals and bind the ones a window needs.
func ExampleBind() {
	ctx := context.Background()
	conn, err := wayland.Connect(ctx) // $WAYLAND_DISPLAY in $XDG_RUNTIME_DIR
	if err != nil {
		log.Fatal(err)
	}
	defer conn.Close()

	reg, globals, err := conn.Registry(ctx)
	if err != nil {
		log.Fatal(err)
	}
	g, ok := wayland.Find(globals, "wl_compositor")
	if !ok {
		log.Fatal("no compositor")
	}
	comp, err := wayland.Bind[wayland.Compositor](reg, g, 4)
	if err != nil {
		log.Fatal(err)
	}
	surface := comp.CreateSurface()
	surface.OnEnter(func(out *wayland.Output) { fmt.Println("on output", out.ID()) })

	for {
		if err := conn.Dispatch(ctx); err != nil { // delivers events to the handlers
			log.Fatal(err)
		}
	}
}

// Connect with an explicit socket and trace the traffic.
func ExampleWithTrace() {
	conn, err := wayland.Connect(context.Background(),
		wayland.WithDisplay("/run/user/1000/wayland-1"),
		wayland.WithTrace(log.Writer()))
	if err != nil {
		log.Fatal(err)
	}
	conn.Close()
}
