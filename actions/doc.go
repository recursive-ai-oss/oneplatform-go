// Package actions is an action map: an app declares named buttons, axes and 2D
// vectors with default bindings on keyboard, mouse, gamepad and touch, grouped
// in contexts that a screen switches on and off, and reads them once per
// frame without caring which device drove them.
//
// Declare once, feed input events, update once a frame, read:
//
//	m := actions.New()
//	err := m.Context("play", func(c *actions.ContextBuilder) {
//		c.Vector("move", actions.Wasd, actions.LeftStick)
//		c.Button("jump", actions.Key(keys.KeySpace), actions.Pad(gamepad.South))
//	})
//	jump, _ := m.Action("jump")
//
//	// each frame:
//	// for each input event: m.Observe(ev)
//	// m.Update(width, height)
//	// if jump.Pressed() { ... }
//
// Players can rebind: [Map.BeginRebind] captures the next input into a binding
// slot, [Map.SetBinding] sets one directly, and [Map.Save] and [Map.Load]
// keep the changes in a small text file. [Driver]s add values from outside the
// devices (tests, replays, on-screen controls); the strongest source wins.
//
// A Map is not safe for concurrent use.
package actions
