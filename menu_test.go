package oneplatform_test

import (
	"errors"
	"fmt"
	"testing"

	"recursiveai.org/go/oneplatform"
	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/menu"
)

func ExampleWindow_ShowContextMenu() {
	// WithHeadlessMenus lets the example run without a display.
	app, _ := oneplatform.New(oneplatform.WithBackend(oneplatform.BackendHeadless), oneplatform.WithHeadlessMenus(true))
	defer app.Close()
	w, _ := app.NewWindow()

	err := w.ShowContextMenu([]menu.Item{{ID: "copy", Label: "Copy"}}, 20, 30)
	if errors.Is(err, oneplatform.ErrUnsupported) {
		return // draw the menu in the program
	}
	app.Injector().ChooseContextMenuItem(w, "copy") // as the user would
	for ev, ok := app.Next(); ok; ev, ok = app.Next() {
		if c, is := ev.(event.ContextMenuClosed); is {
			fmt.Println(c.ID)
		}
	}
	// Output: copy
}

// A menu closes exactly once, also when its window closes, and a bad one never
// opens.
func TestContextMenuClosesOnce(t *testing.T) {
	app, err := oneplatform.New(oneplatform.WithBackend(oneplatform.BackendHeadless), oneplatform.WithHeadlessMenus(true))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	w, _ := app.NewWindow()
	items := []menu.Item{{ID: "a"}, {ID: "off", Disabled: true}}
	if err := w.ShowContextMenu([]menu.Item{{ID: "a"}, {Label: "more", Children: items}}, 0, 0); !errors.Is(err, oneplatform.ErrInvalidMenu) {
		t.Errorf("duplicate ID: %v", err)
	}
	if err := w.ShowContextMenu(items, 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := w.ShowContextMenu(items, 0, 0); !errors.Is(err, oneplatform.ErrMenuOpen) {
		t.Errorf("second menu: %v", err)
	}
	if app.Injector().ChooseContextMenuItem(w, "off") {
		t.Error("chose a disabled item")
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	var closed []string
	for ev, ok := app.Next(); ok; ev, ok = app.Next() {
		if c, is := ev.(event.ContextMenuClosed); is {
			closed = append(closed, c.ID)
		}
	}
	if len(closed) != 1 || closed[0] != "" {
		t.Errorf("closed %q", closed)
	}
}
