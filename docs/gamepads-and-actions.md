# Gamepads and input actions

Declare what your program does as named actions, bind them to keys, buttons and sticks, and read them once per frame.

```go
package main

import (
	"context"
	"log"
	"time"

	"recursiveai.org/go/oneplatform"
	"recursiveai.org/go/oneplatform/actions"
	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/gamepad"
	"recursiveai.org/go/oneplatform/keys"
)

func main() {
	input := actions.New()
	err := input.Context("play", func(c *actions.ContextBuilder) {
		c.Vector("move", actions.Wasd, actions.LeftStick)
		c.Button("jump", actions.Key(keys.KeySpace), actions.Pad(gamepad.South))
	})
	if err != nil {
		log.Fatal(err)
	}
	err = oneplatform.Run(func(app *oneplatform.App) error {
		win, err := app.NewWindow(oneplatform.WithTitle("Game"))
		if err != nil {
			return err
		}
		for !app.QuitRequested() {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second/60)
			err := app.Wait(ctx)
			cancel()
			if err != nil && ctx.Err() == nil {
				return err
			}
			for ev, ok := app.Next(); ok; ev, ok = app.Next() {
				if in, ok := actions.FromEvent(ev); ok {
					input.Observe(in)
				}
				if _, ok := ev.(event.CloseRequested); ok {
					return win.Close()
				}
			}
			w, h := win.Size()
			input.Update(w, h)
			if input.Pressed("jump") {
				log.Print("jump")
			}
			if x, y := input.Vector("move"); x != 0 || y != 0 {
				log.Printf("move %.2f %.2f", x, y)
			}
		}
		return nil
	}, oneplatform.WithGamepadDevices(true))
	if err != nil {
		log.Fatal(err)
	}
}
```

## Actions

Contexts group actions so a menu and the game can use the same keys: `SetActive`, `Activate` and `Deactivate` switch them. Players rebind with `BeginRebind` or `SetBinding`, and `Save` and `Load` keep their changes in a small text file (`actions.DefaultPath(app)` names a place for it). `Map.Injected` and `NewDriver` feed values from tests, replays or on-screen controls. A `Map` is for one goroutine.

## Gamepads

Pads are read from the system only with `WithGamepadDevices(true)`; a web page's pads are read without it. Changes arrive as `event.GamepadConnected`, `GamepadButton` and `GamepadAxis`; `App.Gamepads` has the current state and `Rumble`.

| System | Source | Rumble |
|---|---|---|
| Linux | `/dev/input/event*` | yes |
| Windows | XInput, four pads | yes |
| macOS | the GameController framework | no |
| Browser | the Gamepad API | no |

Every pad is presented in one standard layout (`gamepad.South`, `gamepad.LeftX`, ...). For pads the system does not know, add mapping lines in the `SDL_GameControllerDB` text format with `Manager.AddMappings`. Package `gamepad` also works without a window: `gamepad.NewManager`.
