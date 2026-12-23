package x11

import (
	"errors"
	"fmt"
)

// Sentinel errors. Server-side failures arrive as *Error; failures to
// connect as *ConnectError; malformed server data as *ProtocolError.
var (
	// ErrClosed is returned by operations on a Conn after Close or after the
	// connection to the server was lost.
	ErrClosed = errors.New("x11: connection closed")
	// ErrRequestTooLarge is returned when a request exceeds the maximum
	// length the server accepts (extended by BIG-REQUESTS when available).
	ErrRequestTooLarge = errors.New("x11: request too large")
	// ErrNoFDPassing is returned when file descriptors are sent or expected
	// over a connection that cannot carry them (TCP, or a non-Unix platform).
	ErrNoFDPassing = errors.New("x11: connection cannot pass file descriptors")
	// ErrIDsExhausted is returned when the client's resource id range is used up.
	ErrIDsExhausted = errors.New("x11: resource ids exhausted")
	// ErrNoExtension is returned by the Init functions when the server lacks the extension.
	ErrNoExtension = errors.New("x11: extension not present")
	// ErrReplyTooLarge is returned when a server message exceeds the
	// connection's reply size limit; the connection is closed.
	ErrReplyTooLarge = errors.New("x11: reply larger than the configured limit")
	// ErrLostReply is returned to a request whose reply the server skipped.
	ErrLostReply = errors.New("x11: no reply for request")
)

// ProtocolError reports data from the server that does not follow the
// protocol: a truncated message, an impossible count or an unknown format.
type ProtocolError struct{ What string }

// Error implements error.
func (e *ProtocolError) Error() string { return "x11: protocol error: " + e.What }

// ConnectError reports a failed connection setup. Reason is the text the
// server sent, if any.
type ConnectError struct {
	Reason string
	// Authenticate is true when the server asked for further authentication,
	// which this client does not implement.
	Authenticate bool
}

// Error implements error.
func (e *ConnectError) Error() string {
	if e.Authenticate {
		return "x11: server requires further authentication"
	}
	return "x11: connection refused by server: " + e.Reason
}

// ErrorCode is the code of an X error.
type ErrorCode uint8

// Core error codes. Extension errors are numbered from the extension's first
// error code.
const (
	BadRequest        ErrorCode = 1
	BadValue          ErrorCode = 2
	BadWindow         ErrorCode = 3
	BadPixmap         ErrorCode = 4
	BadAtom           ErrorCode = 5
	BadCursor         ErrorCode = 6
	BadFont           ErrorCode = 7
	BadMatch          ErrorCode = 8
	BadDrawable       ErrorCode = 9
	BadAccess         ErrorCode = 10
	BadAlloc          ErrorCode = 11
	BadColormap       ErrorCode = 12
	BadGContext       ErrorCode = 13
	BadIDChoice       ErrorCode = 14
	BadName           ErrorCode = 15
	BadLength         ErrorCode = 16
	BadImplementation ErrorCode = 17
)

var errorNames = [...]string{
	"", "Request", "Value", "Window", "Pixmap", "Atom", "Cursor", "Font", "Match",
	"Drawable", "Access", "Alloc", "Colormap", "GContext", "IDChoice", "Name",
	"Length", "Implementation",
}

// String returns the protocol name of a core error code.
func (c ErrorCode) String() string {
	if int(c) < len(errorNames) && c != 0 {
		return "Bad" + errorNames[c]
	}
	return fmt.Sprintf("ErrorCode(%d)", uint8(c))
}

// Error is an X error sent by the server. For a request that expects a reply
// it is returned from the call; for a request without a reply it arrives
// through the connection's event queue, in order with the events.
type Error struct {
	Code ErrorCode
	// Sequence is the low 16 bits of the failed request's sequence number.
	Sequence uint16
	// BadValue is the offending resource id, atom or value.
	BadValue uint32
	// Major and Minor identify the failed request.
	Major uint8
	Minor uint16
	// Extension names the extension the error belongs to, empty for core errors.
	Extension string
}

// Error implements error, naming the code, the bad value and the failed request.
func (e *Error) Error() string {
	name := e.Code.String()
	if e.Extension != "" {
		name = fmt.Sprintf("%s error %d", e.Extension, uint8(e.Code))
	}
	return fmt.Sprintf("x11: %s (value 0x%x) in request %d.%d, sequence %d",
		name, e.BadValue, e.Major, e.Minor, e.Sequence)
}

func (*Error) isEvent() {}
