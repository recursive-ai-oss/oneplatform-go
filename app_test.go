package oneplatform_test

import (
	"context"
	"errors"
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

func ExampleWindow_PresentDMABuf() {
	app, _ := oneplatform.New(oneplatform.WithBackend(oneplatform.BackendHeadless))
	defer app.Close()
	win, _ := app.NewWindow()
	// Without DRI3 or a compositor's dma-buf support the program reads its GPU
	// frame back and uses Present instead.
	if !win.CanPresentDMABuf() {
		err := win.PresentDMABuf(oneplatform.DMABufFrame{Width: 1, Height: 1})
		fmt.Println(errors.Is(err, oneplatform.ErrUnsupported))
	}
	// Output:
	// true
}

type chanSource struct{ ch chan event.Event }

func (s chanSource) Events() <-chan event.Event { return s.ch }
func (s chanSource) Close() error               { return nil }

func ExampleWithDeviceSource() {
	src := chanSource{make(chan event.Event, 4)}
	app, _ := oneplatform.New(oneplatform.WithBackend(oneplatform.BackendHeadless),
		oneplatform.WithDeviceSource(func(wake func()) (oneplatform.DeviceSource, error) { return src, nil }))
	defer app.Close()
	src.ch <- event.QuitRequested{}
	_ = app.Pump(context.Background(), -1)
	ev, _ := app.Next()
	fmt.Println(ev.Kind(), app.QuitRequested())
	// Output:
	// quit-requested true
}

func ExampleWindow_DMABufFormats() {
	app, _ := oneplatform.New(oneplatform.WithBackend(oneplatform.BackendHeadless))
	defer app.Close()
	win, _ := app.NewWindow()
	_, err := win.DMABufFormats()
	if errors.Is(err, oneplatform.ErrDMABufUnsupported) {
		fmt.Println("present pixels on the CPU")
	}
	// Output: present pixels on the CPU
}

func ExampleClipboard_SetData() {
	app, err := oneplatform.New(oneplatform.WithBackend(oneplatform.BackendHeadless))
	if err != nil {
		fmt.Println(err)
		return
	}
	defer app.Close()
	// Only macOS carries data beside text so far.
	err = app.Clipboard().SetData(map[string][]byte{"text/html": []byte("<b>hi</b>")}, oneplatform.SelectionClipboard)
	fmt.Println(errors.Is(err, oneplatform.ErrUnsupported))
	// Output: true
}
