//go:build linux

package wayland

import (
	"errors"
	"fmt"
)

var (
	// ErrClosed is returned by operations on a connection after Close.
	ErrClosed = errors.New("wayland: connection closed")
	// ErrDisconnected means the compositor closed its end of the socket.
	// It also matches io.EOF with errors.Is.
	ErrDisconnected = errors.New("wayland: compositor closed the connection")
	// ErrNoRuntimeDir means the display name is relative and XDG_RUNTIME_DIR
	// (or WithRuntimeDir) gave no directory to resolve it in.
	ErrNoRuntimeDir = errors.New("wayland: no runtime directory for a relative display name")
	// ErrMessageTooLarge means a request would not fit the 64 KiB message
	// limit of the wire format.
	ErrMessageTooLarge = errors.New("wayland: message exceeds the 65535-byte wire limit")
	// ErrMalformed marks data from the compositor that breaks the wire
	// format: bad framing, an unknown object or opcode, a truncated or
	// unterminated argument. The connection is closed when it occurs.
	ErrMalformed = errors.New("wayland: malformed message from compositor")
	// ErrTooManyObjects means the object table reached its limit.
	ErrTooManyObjects = errors.New("wayland: too many live objects")
)

// errMalformed and errShort are the internal spellings of ErrMalformed.
var (
	errMalformed = ErrMalformed
	errShort     = fmt.Errorf("%w: argument runs past the end of the message", ErrMalformed)
)

// ProtocolError is a fatal error the compositor reported with
// wl_display.error. After it the compositor closes the connection.
type ProtocolError struct {
	// ObjectID is the object the error is about; Interface is its
	// interface name when the client still knows the object.
	ObjectID  uint32
	Interface string
	// Code is the interface's own error enum value.
	Code uint32
	// Message is the compositor's text.
	Message string
}

// Error implements error.
func (e *ProtocolError) Error() string {
	return fmt.Sprintf("wayland: protocol error on %s@%d, code %d: %s", e.Interface, e.ObjectID, e.Code, e.Message)
}

// VersionError reports a request the bound version of its object does not
// have. It is a programming error: the request is not sent and the connection
// is closed with it, because the client's idea of the object has gone wrong.
type VersionError struct {
	ObjectID uint32
	Have     uint32
	Need     uint32
}

// Error implements error.
func (e *VersionError) Error() string {
	return fmt.Sprintf("wayland: request needs version %d, object %d is bound at version %d", e.Need, e.ObjectID, e.Have)
}

// disconnectError wraps ErrDisconnected so that errors.Is also matches io.EOF.
type disconnectError struct{ eof error }

func (e disconnectError) Error() string        { return ErrDisconnected.Error() }
func (e disconnectError) Is(target error) bool { return target == ErrDisconnected || target == e.eof }
func (e disconnectError) Unwrap() error        { return e.eof }
