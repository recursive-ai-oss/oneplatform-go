# Keyboard and text

A key press and the text it types are two different events. Use `event.Key` for shortcuts and movement, and `event.Text` for anything that goes into a text field.

```go
package app

import (
	"recursiveai.org/go/oneplatform"
	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/keys"
	"recursiveai.org/go/oneplatform/menu"
	"recursiveai.org/go/oneplatform/placement"
)

// Field is a one-line text field.
type Field struct {
	Text, Preedit string
	save          menu.Accelerator
	Save          func(string)
}

// Focus starts text input: input methods work, and their candidate window
// goes beside area.
func (f *Field) Focus(win *oneplatform.Window, area placement.Rect) error {
	var err error
	if f.save, err = menu.ParseAccelerator("Ctrl+S"); err != nil {
		return err
	}
	return win.SetTextInput(oneplatform.TextInput{Active: true, Area: area})
}

// Handle takes one event.
func (f *Field) Handle(ev event.Event) {
	switch e := ev.(type) {
	case event.Text: // committed text, after layout and input method
		f.Text += e.Text
	case event.Composition: // what the input method is still composing
		f.Preedit = e.Text
	case event.Key:
		if !e.Down {
			return
		}
		switch {
		case e.Key == f.save.Key && e.Modifiers == f.save.Modifiers:
			f.Save(f.Text)
		case e.Key == keys.KeyBackspace && f.Text != "":
			r := []rune(f.Text)
			f.Text = string(r[:len(r)-1])
		}
	}
}
```

## Keys

`keys.Key` names a physical position by its W3C UI Events code: `KeyW` is the key above and to the left of the home row on every layout. `event.Key.Modifiers` holds the modifiers, and `Repeat` marks auto-repeat. `App.Input()` tells you what is held right now.

## Text and input methods

Call `Window.SetTextInput` when a text field gets the focus and again when its place changes; call it with `Active: false` when the focus leaves. `Kind`, `ReturnKey` and `Autocorrect` shape on-screen keyboards; desktops ignore them.

`event.Composition` gives the text being composed, with the input method's cursor in UTF-16 units. An empty one ends the composition.

| System | Input method |
|---|---|
| Wayland | the compositor's, through `text-input-v3` |
| X11 | dead keys and Compose sequences only; no input method protocol |
| Windows | IMM |
| macOS | AppKit's text input |
| Browser | the page's, through a hidden input element |

Where text input cannot be provided, `SetTextInput` returns `*TextInputUnavailableError`.

## Keymaps

The Wayland and X11 backends translate keys with package `xkb`, which reads XKB keymap text. You need it only if you have keycodes of your own to translate, for example from a remote session.
