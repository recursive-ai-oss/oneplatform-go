//go:build linux && !android

package oneplatform

import (
	"recursiveai.org/go/oneplatform/appearance"
	"recursiveai.org/go/oneplatform/internal/pointers"
)

// localLook is what is known of the appearance without asking the desktop.
func localLook() appearance.Settings {
	mouse, touch := pointers.Read()
	s := appearance.Settings{HasMouse: mouse || !touch, HasTouch: touch}
	if !s.HasMouse {
		s.PrimaryPointer = appearance.PointerCoarse
	}
	return s
}
