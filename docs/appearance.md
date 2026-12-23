# Appearance and region

Follow the user's dark mode, accent colour, contrast, motion and text size.

```go
package app

import (
	"recursiveai.org/go/oneplatform"
	"recursiveai.org/go/oneplatform/appearance"
	"recursiveai.org/go/oneplatform/event"
)

func handle(a *oneplatform.App, ev event.Event, restyle func(dark bool, textScale float64)) {
	if _, ok := ev.(event.AppearanceChanged); !ok {
		return
	}
	s := a.Appearance()
	scale := s.TextScale
	if scale == 0 {
		scale = 1
	}
	restyle(s.Scheme == appearance.SchemeDark, scale)
}
```

Read `App.Appearance` at startup too. On a Linux desktop the first call returns the defaults and the answer arrives as `event.AppearanceChanged`.

The values come from the XDG settings portal on Linux, the user's settings on Windows, AppKit on macOS and CSS media queries in a browser. `App.OverrideAppearance` replaces them, to see your program in another appearance. A program without an `App` uses `appearance.Watch`.

## Region

```go
package app

import "recursiveai.org/go/oneplatform/region"

func paper() string {
	if r := region.Current(); r.Territory == "US" || r.Territory == "CA" {
		return "na_letter_8.5x11in"
	}
	return "iso_a4_210x297mm"
}
```

`region.Current` gives the user's country code and units.

## Pointing devices

`PrimaryPointer`, `HasMouse` and `HasTouch` say what the person can point with, as the CSS `pointer` and `any-pointer` features do. Linux reads the kernel's input device list, so they are there before the desktop answers; a touch screen with no mouse makes the primary pointer coarse.
