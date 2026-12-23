package oneplatform

import (
	"errors"
	"testing"
)

func TestRefusalsAreUnsupported(t *testing.T) {
	for _, err := range []error{
		&MobileCapabilityError{},
		&KeepAboveUnavailableError{},
		&TextInputUnavailableError{},
		&OverlayUnavailableError{},
		&ActivationUnavailableError{},
	} {
		if !errors.Is(err, errors.ErrUnsupported) || !errors.Is(err, ErrPlatform) {
			t.Errorf("%T does not match both ErrUnsupported and ErrPlatform", err)
		}
	}
}
