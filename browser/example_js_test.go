//go:build js && wasm

package browser_test

import (
	"context"
	"fmt"
	"time"

	"recursiveai.org/go/oneplatform/browser"
)

// A WebSocket is polled, so a program with its own loop needs no callbacks.
func ExampleDialWebSocket() {
	ws, err := browser.DialWebSocket("wss://example.org/socket")
	if err != nil {
		return
	}
	defer ws.Close()
	for ws.State() == browser.Connecting {
		time.Sleep(10 * time.Millisecond)
	}
	if err := ws.SendText("hello"); err != nil {
		fmt.Println("not open:", err)
	}
	if msg, ok := ws.Receive(); ok {
		fmt.Println(string(msg))
	}
}

// Files keeps bytes across page reloads.
func ExampleFileArea() {
	if err := browser.Files().Open(context.Background()); err != nil {
		return // memory only
	}
	_ = browser.Files().Write("settings/theme", []byte("dark"))
	b, _ := browser.Files().Read("settings/theme")
	fmt.Println(string(b), browser.Files().List("settings/"))
}

// A development build answers messages a tool posts from the page.
func ExampleSetControlHandler() {
	browser.SetControlHandler(func(_ context.Context, msg string) (string, error) {
		return "echo:" + msg, nil
	})
}

// Frames run only while started.
func ExampleStartFrames() {
	browser.StartFrames(func(t float64) { _ = t })
	browser.StopFrames()
}
