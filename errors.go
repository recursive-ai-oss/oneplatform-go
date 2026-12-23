package oneplatform

import (
	"recursiveai.org/go/oneplatform/internal/errs"

	"errors"

	"recursiveai.org/go/oneplatform/internal/backend"
)

// Errors returned by the package; test with errors.Is or errors.As.
var (
	// ErrUnsupported means the window system cannot do the operation, for
	// example moving a window on Wayland. It matches [errors.ErrUnsupported].
	ErrUnsupported = backend.ErrUnsupported
	// ErrDMABufUnsupported means the session cannot import dma-bufs
	// (see [Window.DMABufFormats]); present pixels through the CPU instead.
	// It also matches [ErrUnsupported].
	ErrDMABufUnsupported = backend.ErrDMABufUnsupported
	// ErrClosed means the window or application is closed.
	ErrClosed = backend.ErrClosed
	// ErrNoDisplay means no window system could be reached: no display is
	// named by the environment, or the named one does not answer.
	ErrNoDisplay = backend.ErrNoDisplay
	// ErrBackendUnavailable means the backend asked for is not built for this
	// operating system. It also matches [errors.ErrUnsupported].
	ErrBackendUnavailable = backend.ErrBackendUnavailable
)

// ErrPlatform is matched by errors.Is for every error that reports a window
// system condition: the typed errors below and the sentinels above.
var ErrPlatform = backend.ErrPlatform

// PlatformError is a window system failure with a message and an optional
// cause. It matches [ErrPlatform].
type PlatformError struct {
	// Message says what failed.
	Message string
	// Err is the underlying cause, or nil.
	Err error
}

// Error returns the message.
func (e *PlatformError) Error() string { return e.Message }

// Unwrap returns the cause and ErrPlatform.
func (e *PlatformError) Unwrap() []error {
	if e.Err != nil {
		return []error{e.Err, ErrPlatform}
	}
	return []error{ErrPlatform}
}

// MobileCapabilityError is returned where a mobile host lacks something the
// program needs. It matches [ErrPlatform] and [errors.ErrUnsupported].
type MobileCapabilityError struct {
	// Capability names what is missing and Expected what the host must
	// provide.
	Capability, Expected string
}

// Error names the missing capability.
func (e *MobileCapabilityError) Error() string {
	return "mobile capability unavailable: " + e.Capability + " (expected " + e.Expected + ")"
}

// Unwrap returns ErrPlatform and errors.ErrUnsupported.
func (e *MobileCapabilityError) Unwrap() []error { return []error{ErrPlatform, errors.ErrUnsupported} }

// KeepAboveUnavailableError is returned by [Window.SetKeepAbove] where the
// window system gives no route to keep a window above others. It matches
// [ErrPlatform] and [errors.ErrUnsupported].
type KeepAboveUnavailableError struct {
	// Message says what failed and Requirement what would provide a route.
	Message, Requirement string
}

// Error returns the message.
func (e *KeepAboveUnavailableError) Error() string { return e.Message }

// Unwrap returns ErrPlatform and errors.ErrUnsupported.
func (e *KeepAboveUnavailableError) Unwrap() []error {
	return []error{ErrPlatform, errors.ErrUnsupported}
}

// OverlayUnavailableError is returned when an overlay window is asked for and
// the window system has no overlays and no fallback was requested. It matches
// [ErrOverlayUnavailable] and [ErrPlatform].
type OverlayUnavailableError struct {
	// Message says what failed.
	Message string
}

// Error returns the message.
func (e *OverlayUnavailableError) Error() string { return e.Message }

// Unwrap returns ErrOverlayUnavailable and ErrPlatform.
func (e *OverlayUnavailableError) Unwrap() []error {
	return []error{ErrOverlayUnavailable, ErrPlatform}
}

// ActivationUnavailableError is returned by [Window.Activate] where the window
// system refuses to focus a window the user did not just interact with. It
// matches [ErrPlatform] and [errors.ErrUnsupported].
type ActivationUnavailableError struct {
	// Message says what failed and Requirement what would be needed.
	Message, Requirement string
}

// Error returns the message.
func (e *ActivationUnavailableError) Error() string { return e.Message }

// Unwrap returns ErrPlatform and errors.ErrUnsupported.
func (e *ActivationUnavailableError) Unwrap() []error {
	return []error{ErrPlatform, errors.ErrUnsupported}
}

// TextInputUnavailableError is returned by [Window.SetTextInput] where text
// input cannot be provided. It matches a [*MobileCapabilityError] with the same
// values, [ErrPlatform] and [errors.ErrUnsupported].
type TextInputUnavailableError struct {
	// Capability names what is missing and Expected what the host must
	// provide.
	Capability, Expected string
}

// Error names the missing capability.
func (e *TextInputUnavailableError) Error() string {
	return "text input unavailable: " + e.Capability + " (expected " + e.Expected + ")"
}

// Unwrap returns the MobileCapabilityError.
func (e *TextInputUnavailableError) Unwrap() error {
	return &MobileCapabilityError{Capability: e.Capability, Expected: e.Expected}
}

// ErrOverlayUnavailable matches every [OverlayUnavailableError] with
// errors.Is.
var ErrOverlayUnavailable = errs.Unsupported("oneplatform: overlay windows are not available")

// backendError carries a backend's error under the public types.
type backendError struct{ err, public error }

func (e *backendError) Error() string   { return e.err.Error() }
func (e *backendError) Unwrap() []error { return []error{e.public, e.err} }

// wrapErr makes the typed errors of a backend match the types of this package.
func wrapErr(err error) error {
	var public error
	var (
		above   *backend.KeepAboveUnavailableError
		overlay *backend.OverlayUnavailableError
		focus   *backend.ActivationUnavailableError
		text    *backend.TextInputUnavailableError
		mobile  *backend.MobileCapabilityError
	)
	switch {
	case errors.As(err, &above):
		public = &KeepAboveUnavailableError{above.Message, above.Requirement}
	case errors.As(err, &overlay):
		public = &OverlayUnavailableError{overlay.Message}
	case errors.As(err, &focus):
		public = &ActivationUnavailableError{focus.Message, focus.Requirement}
	case errors.As(err, &text):
		public = &TextInputUnavailableError{text.Capability, text.Expected}
	case errors.As(err, &mobile):
		public = &MobileCapabilityError{mobile.Capability, mobile.Expected}
	default:
		return err
	}
	return &backendError{err, public}
}
