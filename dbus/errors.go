package dbus

import (
	"recursiveai.org/go/oneplatform/internal/errs"

	"errors"
	"fmt"
)

var (
	// ErrMalformed is wrapped by every error caused by input that violates the
	// wire format: truncated or oversized frames, bad padding, invalid
	// strings, signatures, names or header fields.
	ErrMalformed = errors.New("dbus: malformed message")

	// ErrInvalid is wrapped by every error caused by an invalid argument from
	// the caller: a value that does not fit its signature, an invalid name, a
	// message missing a required header field.
	ErrInvalid = errors.New("dbus: invalid argument")

	// ErrClosed is returned by operations on a closed [Conn]. The error that
	// ended the connection, if any, is also wrapped and available through
	// [errors.Unwrap] chains and [Conn.Err].
	ErrClosed = errors.New("dbus: connection closed")

	// ErrAuth is wrapped by every error from the authentication handshake.
	ErrAuth = errors.New("dbus: authentication failed")

	// ErrAddress is wrapped by every error from a bus address that cannot be
	// parsed or connected to.
	ErrAddress = errors.New("dbus: bad address")

	// ErrExists is returned by [Conn.Export] when the path is already exported.
	ErrExists = errors.New("dbus: path already exported")

	// ErrUnsupported is returned for features the platform or the peer lacks,
	// such as passing file descriptors on a bus that did not agree to it.
	ErrUnsupported = errs.Unsupported("dbus: unsupported")
)

// Error is an error reply from a peer, or an error an exported method returns
// to be sent as one. Callers branch on it with [errors.As].
type Error struct {
	// Name is the D-Bus error name, for example
	// "org.freedesktop.DBus.Error.UnknownMethod".
	Name string
	// Text is the human-readable message: the first body argument when it is
	// a string, otherwise empty.
	Text string
	// Body is the full reply body.
	Body []any
}

// Error implements error.
func (e *Error) Error() string {
	if e.Text == "" {
		return e.Name
	}
	return e.Name + ": " + e.Text
}

// Standard error names from the specification (Message Bus Messages).
const (
	ErrorNameFailed           = "org.freedesktop.DBus.Error.Failed"
	ErrorNameInvalidArgs      = "org.freedesktop.DBus.Error.InvalidArgs"
	ErrorNameUnknownMethod    = "org.freedesktop.DBus.Error.UnknownMethod"
	ErrorNameUnknownObject    = "org.freedesktop.DBus.Error.UnknownObject"
	ErrorNameUnknownInterface = "org.freedesktop.DBus.Error.UnknownInterface"
	ErrorNameUnknownProperty  = "org.freedesktop.DBus.Error.UnknownProperty"
	ErrorNamePropertyReadOnly = "org.freedesktop.DBus.Error.PropertyReadOnly"
	ErrorNameServiceUnknown   = "org.freedesktop.DBus.Error.ServiceUnknown"
	ErrorNameNameHasNoOwner   = "org.freedesktop.DBus.Error.NameHasNoOwner"
	ErrorNameNoReply          = "org.freedesktop.DBus.Error.NoReply"
)

func malformed(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrMalformed}, args...)...)
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrInvalid}, args...)...)
}
