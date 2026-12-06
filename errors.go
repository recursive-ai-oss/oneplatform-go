package oneplatform

import (
	"errors"

	"recursiveai.org/go/oneplatform/internal/backend"
)

// Errors returned by the package; test with errors.Is or errors.As.
var (
	// ErrUnsupported means the window system cannot do the operation, for
	// example moving a window on Wayland.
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
	// operating system.
	ErrBackendUnavailable = errors.New("oneplatform: backend not available on this system")
)

// ErrPlatform is matched by errors.Is for every error that reports a window
// system condition: the typed errors below and the sentinels above.
var ErrPlatform = backend.ErrPlatform

// MobileCapabilityError is returned where a mobile host lacks something the
// program needs; Capability names it and Expected says what the host must
// provide.
type MobileCapabilityError = backend.MobileCapabilityError

// PlatformError is a window system failure with a message and an optional
// cause. It matches [ErrPlatform].
type PlatformError struct {
	// Message says what failed.
	Message string
	// Err is the underlying cause, or nil.
	Err error
}

func (e *PlatformError) Error() string { return e.Message }

// Unwrap returns the cause and ErrPlatform.
func (e *PlatformError) Unwrap() []error {
	if e.Err != nil {
		return []error{e.Err, ErrPlatform}
	}
	return []error{ErrPlatform}
}

// KeepAboveUnavailableError is returned by [Window.SetKeepAbove] where the
// window system gives no route to keep a window above others. Requirement
// names what would provide one.
type KeepAboveUnavailableError = backend.KeepAboveUnavailableError

// OverlayUnavailableError is returned when an overlay window is asked for and
// the window system has no overlays and no fallback was requested.
type OverlayUnavailableError = backend.OverlayUnavailableError

// ActivationUnavailableError is returned by [Window.Activate] where the window
// system refuses to focus a window the user did not just interact with.
type ActivationUnavailableError = backend.ActivationUnavailableError

// TextInputUnavailableError is returned by [Window.SetTextInput] where text
// input cannot be provided.
type TextInputUnavailableError = backend.TextInputUnavailableError

// ErrOverlayUnavailable matches every [OverlayUnavailableError] with
// errors.Is.
var ErrOverlayUnavailable = errors.New("oneplatform: overlay windows are not available")

func wrapErr(err error) error {
	var o *OverlayUnavailableError
	if errors.As(err, &o) {
		return errors.Join(ErrOverlayUnavailable, err)
	}
	return err
}
