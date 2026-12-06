package oneplatform_test

import (
	"context"
	"fmt"
	"time"

	"recursiveai.org/go/oneplatform"
	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/keys"
)

func ExampleApp_headless() {
	app, err := oneplatform.New(oneplatform.WithBackend(oneplatform.BackendHeadless))
	if err != nil {
		fmt.Println(err)
		return
	}
	defer app.Close()
	win, _ := app.NewWindow(oneplatform.Title("Hello"), oneplatform.Size(400, 300))
	app.Injector().Key(win, keys.KeyA, true)
	app.Injector().Text(win, "a")
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	n := 0
	for ev := range app.Events(ctx) {
		fmt.Println(ev.Kind())
		if n++; n == 2 {
			break
		}
	}
	// Output:
	// key
	// text
}

func ExampleInjector_touch() {
	app, _ := oneplatform.New(oneplatform.WithBackend(oneplatform.BackendHeadless))
	defer app.Close()
	win, _ := app.NewWindow()
	app.Injector().TouchDown(win, 1, 10, 20)
	for {
		ev, ok := app.Next()
		if !ok {
			break
		}
		switch e := ev.(type) {
		case event.PointerButton:
			fmt.Println(ev.Kind(), e.Down)
		default:
			fmt.Println(ev.Kind())
		}
	}
	// Output:
	// touch
	// pointer-move
	// pointer-button true
}
