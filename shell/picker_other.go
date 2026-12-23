//go:build !windows && !(darwin && !ios && (amd64 || arm64))

package shell

import (
	"context"
	"image/color"
)

const colorPickerAvailable = false

func pickColor(context.Context, ColorPicker) (color.NRGBA, error) {
	return color.NRGBA{}, &UnavailableError{Service: "colour chooser", Requirement: "this system has none; show a popup in the program"}
}
