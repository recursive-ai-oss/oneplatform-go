# Autofill and password managers

If you draw your own text fields, tell the system what they are.

```go
package app

import (
	"recursiveai.org/go/oneplatform"
	"recursiveai.org/go/oneplatform/a11y"
	"recursiveai.org/go/oneplatform/event"
)

func describeLogin(win *oneplatform.Window, user, password string, focused int) error {
	return win.SetAutofillFields([]oneplatform.AutofillField{
		{ID: 1, Hint: oneplatform.HintUsername, Label: "User name", Value: user, Bounds: a11y.Rect{X: 20, Y: 20, Width: 240, Height: 32}},
		{ID: 2, Hint: oneplatform.HintCurrentPassword, Label: "Password", Value: password, Secret: true, Bounds: a11y.Rect{X: 20, Y: 60, Width: 240, Height: 32}},
	}, focused)
}

func handle(ev event.Event, set func(field int, text string)) {
	if e, ok := ev.(event.AutofillFill); ok {
		set(e.Field, e.Text) // as if typed
	}
}
```

Call `CompleteAutofill` when the form is submitted and `CancelAutofill` when it is abandoned. `ParseAutofillToken` reads an HTML `autocomplete` value.

`Window.AutofillSupport` says what the system does with the fields:

| System | Support |
|---|---|
| macOS | field hints; password managers reach fields through accessibility |
| Windows | password managers reach fields through accessibility |
| Linux | none |
| Browser | none here: the browser fills its own inputs |

System autofill writing values and offering to save them is for phones, which are not in this release.
