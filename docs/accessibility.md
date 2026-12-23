# Accessibility

A window of your own pixels says nothing to a screen reader until you describe it. Describe what is there as a tree of `a11y.Node` values, and serve it through an `a11y.Provider`.

```go
package app

import (
	"context"
	"errors"
	"sync"

	"recursiveai.org/go/oneplatform"
	"recursiveai.org/go/oneplatform/a11y"
)

const (
	rootID a11y.NodeID = iota + 1
	buttonID
)

// counter is a window with one button that counts its presses.
type counter struct {
	mu      sync.Mutex // a bridge calls from goroutines of its own
	presses int
	post    func(func()) bool
	pressed func()
}

func (c *counter) Root() a11y.NodeID    { return rootID }
func (c *counter) Focused() a11y.NodeID { return buttonID }

func (c *counter) Node(id a11y.NodeID) (a11y.Node, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch id {
	case rootID:
		return a11y.Node{ID: id, Role: a11y.RoleGroup, Children: []a11y.NodeID{buttonID}}, true
	case buttonID:
		name := "Count"
		if c.presses > 0 {
			name = "Count again"
		}
		return a11y.Node{
			ID: id, Parent: rootID, Role: a11y.RoleButton, Name: name,
			States:  a11y.StateFocusable | a11y.StateFocused,
			Actions: []a11y.Action{a11y.ActionPress},
			Bounds:  a11y.Rect{X: 20, Y: 20, Width: 120, Height: 32},
		}, true
	}
	return a11y.Node{}, false
}

func (c *counter) HitTest(x, y float64) a11y.NodeID {
	if (a11y.Rect{X: 20, Y: 20, Width: 120, Height: 32}).Contains(x, y) {
		return buttonID
	}
	return rootID
}

// Perform hands the press to the app's goroutine; it must not block.
func (c *counter) Perform(id a11y.NodeID, action a11y.Action, _ a11y.ActionArgs) bool {
	return id == buttonID && action == a11y.ActionPress && c.post(c.pressed)
}

// expose serves the tree of win. Close the bridge it returns.
func expose(app *oneplatform.App, win *oneplatform.Window) (a11y.Bridge, error) {
	c := &counter{post: app.Post}
	bridge, err := win.Accessibility(context.Background(), c)
	if errors.Is(err, errors.ErrUnsupported) {
		return nil, nil // no service here
	}
	if err != nil {
		return nil, err
	}
	c.pressed = func() {
		c.mu.Lock()
		c.presses++
		c.mu.Unlock()
		bridge.Notify(a11y.Notification{Kind: a11y.NotifyName, Node: buttonID})
	}
	return bridge, nil
}
```

## How it works

- **Pull.** The tree is asked for only when assistive technology wants it, so an app nobody inspects builds nothing.
- **Tell what changed.** Update your tree first, then `Notify` with the node and the kind of change. `NotifyAnnounce` speaks a message of its own.
- **IDs** are yours. Keep a node's ID while the node exists; 0 means none.
- **Roles, states, actions and relations** follow WAI-ARIA 1.2.
- **Big lists and tables** need not be in the tree whole: `PosInSet`, `SetSize` and `Table` give each item its place.
- **Threads.** A provider must be safe for concurrent use and must not block. Linux and Windows call it from the bridge's goroutines, macOS from the main goroutine while the app pumps events.

## Systems

| System | Service |
|---|---|
| Linux | AT-SPI2 (Orca) |
| Windows | UI Automation (Narrator, NVDA) |
| macOS | NSAccessibility (VoiceOver) |
| Browser | none: `Window.Accessibility` returns an error |

If your UI is made with [oneapp](https://pkg.go.dev/recursiveai.org/go/oneapp), it does this for you.

On Linux, package `a11y/atspi` also serves a tree without a window of this library (`atspi.Attach`).

## Testing

Call your provider directly in tests (`a11y.ChildCount`, `a11y.Child` walk it). To check what a system sees, use its inspector: Accerciser on Linux, Accessibility Insights on Windows, Accessibility Inspector on macOS.
