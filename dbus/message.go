package dbus

import (
	"encoding/binary"
	"fmt"
	"os"
)

// MessageType is the type byte of a message header.
type MessageType uint8

// Message types (specification, Message Protocol).
const (
	TypeMethodCall   MessageType = 1
	TypeMethodReturn MessageType = 2
	TypeError        MessageType = 3
	TypeSignal       MessageType = 4
)

// String returns the value's name.
func (t MessageType) String() string {
	switch t {
	case TypeMethodCall:
		return "method_call"
	case TypeMethodReturn:
		return "method_return"
	case TypeError:
		return "error"
	case TypeSignal:
		return "signal"
	}
	return fmt.Sprintf("MessageType(%d)", uint8(t))
}

// Flags are the header flag bits of a message.
type Flags uint8

// Header flags (specification, Message Protocol).
const (
	// FlagNoReplyExpected tells the receiver not to send a reply.
	FlagNoReplyExpected Flags = 0x1
	// FlagNoAutoStart forbids the bus to start the destination service.
	FlagNoAutoStart Flags = 0x2
	// FlagAllowInteractiveAuthorization lets the receiver prompt the user
	// to authorise the call.
	FlagAllowInteractiveAuthorization Flags = 0x4
)

// Header field codes (specification, Header Fields).
const (
	fieldPath        = 1
	fieldInterface   = 2
	fieldMember      = 3
	fieldErrorName   = 4
	fieldReplySerial = 5
	fieldDestination = 6
	fieldSender      = 7
	fieldSignature   = 8
	fieldUnixFDs     = 9
)

// Message is one D-Bus message. Build outgoing messages with the constructors
// or by filling the fields; messages from [Unmarshal] or a [Conn] have every
// field set from the wire.
type Message struct {
	// Type is the message type.
	Type MessageType
	// Flags are the header flags.
	Flags Flags
	// Serial identifies the message on its connection; 0 means a [Conn]
	// assigns the next one when sending. [Message.Marshal] requires it set.
	Serial uint32
	// ReplySerial is the Serial of the call a method return or error answers.
	ReplySerial uint32
	// Path is the object a call or signal addresses.
	Path ObjectPath
	// Interface is the interface of a call or signal. It may be empty for
	// calls.
	Interface string
	// Member is the method or signal name.
	Member string
	// ErrorName is the name carried by an error message.
	ErrorName string
	// Destination is the bus name the message is addressed to.
	Destination string
	// Sender is the unique name of the sender, filled in by the bus.
	Sender string
	// Signature is the signature of Body. When empty on an outgoing message
	// it is inferred from the Go types of Body ([SignatureOf]); set it to
	// encode values that need an explicit signature.
	Signature Signature
	// Body holds the arguments: the values to send, or on a received message
	// the dynamic decoding of the body (see the package documentation).
	Body []any
	// Files holds the file descriptors a message carries. A value of type
	// [UnixFD] in Body is an index into Files.
	Files []*os.File
	// Order is the byte order [Message.Marshal] uses, nil meaning little
	// endian, and on received messages the order of the wire.
	Order binary.ByteOrder

	raw  []byte // the marshalled body of a received message
	nfds int    // the unix_fds header field of a received message
}

// NewMethodCall returns a method call to dest (which may be empty on a
// peer-to-peer connection).
func NewMethodCall(dest string, path ObjectPath, iface, member string, body ...any) *Message {
	return &Message{Type: TypeMethodCall, Destination: dest, Path: path, Interface: iface, Member: member, Body: body}
}

// NewSignal returns a signal for broadcast.
func NewSignal(path ObjectPath, iface, member string, body ...any) *Message {
	return &Message{Type: TypeSignal, Path: path, Interface: iface, Member: member, Body: body}
}

// NewReply returns the method return answering the call m.
func (m *Message) NewReply(body ...any) *Message {
	return &Message{Type: TypeMethodReturn, ReplySerial: m.Serial, Destination: m.Sender, Body: body}
}

// NewError returns the error message answering the call m. When text is not
// empty it is the error's single string argument.
func (m *Message) NewError(name, text string) *Message {
	r := &Message{Type: TypeError, ErrorName: name, ReplySerial: m.Serial, Destination: m.Sender}
	if text != "" {
		r.Body = []any{text}
	}
	return r
}

// MaxFiles is the most file descriptors one message sends; bus daemons refuse
// more by default.
const MaxFiles = 16

// FDCount returns the number of file descriptors the message carries: for one
// parsed from bytes, the number its header announces.
func (m *Message) FDCount() int { return max(m.nfds, len(m.Files)) }

// AddFile appends f to m.Files and returns the [UnixFD] index to put in the
// body. The caller keeps ownership of f; sending duplicates the descriptor.
func (m *Message) AddFile(f *os.File) UnixFD {
	m.Files = append(m.Files, f)
	return UnixFD(len(m.Files) - 1)
}

// Store decodes the body into the values dst point to, as [Decode] does.
func (m *Message) Store(dst ...any) error {
	if m.raw != nil {
		return Decode(m.byteOrder(), m.Signature, m.raw, dst...)
	}
	raw, sig, err := m.encodeBody()
	if err != nil {
		return err
	}
	return Decode(m.byteOrder(), sig, raw, dst...)
}

func (m *Message) byteOrder() binary.ByteOrder {
	if m.Order == nil {
		return binary.LittleEndian
	}
	return m.Order
}

// encodeBody marshals Body with Signature (inferred when empty).
func (m *Message) encodeBody() ([]byte, Signature, error) {
	if len(m.Body) == 0 {
		if m.Signature != "" {
			return nil, "", invalid("signature %q needs values, the body is empty", m.Signature)
		}
		return nil, "", nil
	}
	return Encode(m.byteOrder(), m.Signature, m.Body...)
}

// validate checks the header fields the message type requires and the syntax
// of every name.
func (m *Message) validate() error {
	switch m.Type {
	case TypeMethodCall:
		if m.Path == "" || m.Member == "" {
			return invalid("a method call needs a path and a member")
		}
	case TypeMethodReturn:
		if m.ReplySerial == 0 {
			return invalid("a method return needs a reply serial")
		}
	case TypeError:
		if m.ErrorName == "" || m.ReplySerial == 0 {
			return invalid("an error needs an error name and a reply serial")
		}
	case TypeSignal:
		if m.Path == "" || m.Interface == "" || m.Member == "" {
			return invalid("a signal needs a path, an interface and a member")
		}
	default:
		return invalid("unknown message type %d", uint8(m.Type))
	}
	if m.Path != "" && !m.Path.Valid() {
		return invalid("invalid object path %q", m.Path)
	}
	if m.Interface != "" && !ValidInterfaceName(m.Interface) {
		return invalid("invalid interface name %q", m.Interface)
	}
	if m.Member != "" && !ValidMemberName(m.Member) {
		return invalid("invalid member name %q", m.Member)
	}
	if m.ErrorName != "" && !ValidInterfaceName(m.ErrorName) {
		return invalid("invalid error name %q", m.ErrorName)
	}
	if m.Destination != "" && !ValidBusName(m.Destination) {
		return invalid("invalid destination %q", m.Destination)
	}
	if m.Sender != "" && !ValidBusName(m.Sender) {
		return invalid("invalid sender %q", m.Sender)
	}
	return nil
}

// Marshal returns the wire form of m in m.Order (little endian when nil). The
// header fields are written in a fixed order; the specification leaves it
// free. The error wraps [ErrInvalid].
func (m *Message) Marshal() ([]byte, error) { return m.AppendMarshal(nil) }

// AppendMarshal is [Message.Marshal] appending to dst.
func (m *Message) AppendMarshal(dst []byte) ([]byte, error) {
	if err := m.validate(); err != nil {
		return nil, err
	}
	if m.Serial == 0 {
		return nil, invalid("a message needs a non-zero serial")
	}
	order := orderOf(m.byteOrder())
	body, sig, err := m.encodeBody()
	if err != nil {
		return nil, err
	}
	if len(body) > MaxMessageLength {
		return nil, invalid("body of %d bytes exceeds %d", len(body), MaxMessageLength)
	}
	e := &encoder{order: order}
	eb := byte('l')
	if order == binary.ByteOrder(binary.BigEndian) {
		eb = 'B'
	}
	e.buf = append(e.buf, eb, byte(m.Type), byte(m.Flags), 1)
	e.buf = order.AppendUint32(e.buf, uint32(len(body)))
	e.buf = order.AppendUint32(e.buf, m.Serial)
	e.buf = order.AppendUint32(e.buf, 0)
	start := len(e.buf)
	str := func(code byte, vsig byte, s string) {
		if s == "" {
			return
		}
		e.pad(8)
		e.buf = append(e.buf, code, 1, vsig, 0)
		if vsig == 'g' {
			e.sig(s)
		} else {
			e.str(s)
		}
	}
	u32 := func(code byte, v uint32) {
		e.pad(8)
		e.buf = append(e.buf, code, 1, 'u', 0)
		e.u32(v)
	}
	str(fieldPath, 'o', string(m.Path))
	str(fieldInterface, 's', m.Interface)
	str(fieldMember, 's', m.Member)
	str(fieldErrorName, 's', m.ErrorName)
	if m.ReplySerial != 0 {
		u32(fieldReplySerial, m.ReplySerial)
	}
	str(fieldDestination, 's', m.Destination)
	str(fieldSender, 's', m.Sender)
	str(fieldSignature, 'g', string(sig))
	if len(m.Files) > 0 {
		u32(fieldUnixFDs, uint32(len(m.Files)))
	}
	n := len(e.buf) - start
	if n > MaxArrayLength {
		return nil, invalid("header fields of %d bytes exceed %d", n, MaxArrayLength)
	}
	order.PutUint32(e.buf[start-4:], uint32(n))
	e.pad(8)
	e.buf = append(e.buf, body...)
	if len(e.buf) > MaxMessageLength {
		return nil, invalid("message of %d bytes exceeds %d", len(e.buf), MaxMessageLength)
	}
	return append(dst, e.buf...), nil
}

// FrameLength returns the total length in bytes of the message whose first 16
// bytes are header: the fixed header and the length of the header-field array
// are enough to frame a message on a stream. It fails, wrapping
// [ErrMalformed], when header is shorter than 16 bytes, starts with neither
// 'l' nor 'B', or announces a field array over 64 MiB or a message over 128
// MiB.
func FrameLength(header []byte) (int, error) { return frameLength(header, MaxMessageLength) }

func frameLength(h []byte, limit int) (int, error) {
	if len(h) < 16 {
		return 0, malformed("a message header is 16 bytes, got %d", len(h))
	}
	var order binary.ByteOrder
	switch h[0] {
	case 'l':
		order = binary.LittleEndian
	case 'B':
		order = binary.BigEndian
	default:
		return 0, malformed("byte order marker %#x is neither 'l' nor 'B'", h[0])
	}
	body := uint64(order.Uint32(h[4:]))
	fields := uint64(order.Uint32(h[12:]))
	if fields > MaxArrayLength {
		return 0, malformed("header fields of %d bytes exceed %d", fields, MaxArrayLength)
	}
	total := (16+fields+7)&^7 + body
	if total > uint64(limit) {
		return 0, malformed("message of %d bytes exceeds %d", total, limit)
	}
	return int(total), nil
}

// Unmarshal parses exactly one message from data, in either byte order,
// checking everything the specification lets a reader check: the framing, the
// protocol version, the required header fields of the message type, name and
// string syntax, zero padding and the body against its signature. The error
// wraps [ErrMalformed]. Header fields with codes this package does not know
// are skipped, as the specification requires.
func Unmarshal(data []byte) (*Message, error) { return unmarshal(data, MaxMessageLength) }

func unmarshal(data []byte, limit int) (*Message, error) {
	total, err := frameLength(data, limit)
	if err != nil {
		return nil, err
	}
	if len(data) < total {
		return nil, malformed("message announces %d bytes, got %d", total, len(data))
	}
	if len(data) > total {
		return nil, malformed("%d bytes after the end of the message", len(data)-total)
	}
	var order binary.ByteOrder = binary.LittleEndian
	if data[0] == 'B' {
		order = binary.BigEndian
	}
	m := &Message{Type: MessageType(data[1]), Flags: Flags(data[2]), Order: order}
	if m.Type == 0 {
		return nil, malformed("message type 0 is invalid")
	}
	if data[3] != 1 {
		return nil, malformed("protocol version %d is not 1", data[3])
	}
	bodyLen := int(order.Uint32(data[4:]))
	m.Serial = order.Uint32(data[8:])
	if m.Serial == 0 {
		return nil, malformed("serial 0 is invalid")
	}
	fieldsEnd := 16 + int(order.Uint32(data[12:]))
	d := &decoder{buf: data[:fieldsEnd], pos: 16, order: order}
	var seen uint16
	for d.pos < fieldsEnd {
		if err := d.pad(8); err != nil {
			return nil, err
		}
		code, err := d.u8()
		if err != nil {
			return nil, err
		}
		if code == 0 {
			return nil, malformed("header field code 0 is invalid")
		}
		vsig, err := d.signature()
		if err != nil {
			return nil, err
		}
		if !vsig.IsSingle() {
			return nil, malformed("header field %d has signature %q, want one complete type", code, vsig)
		}
		if code <= fieldUnixFDs {
			bit := uint16(1) << code
			if seen&bit != 0 {
				return nil, malformed("header field %d appears twice", code)
			}
			seen |= bit
		}
		if want := fieldType(code); want != "" && vsig != want {
			return nil, malformed("header field %d has type %q, want %q", code, vsig, want)
		}
		switch code {
		case fieldPath:
			var p ObjectPath
			p, err = d.objectPath()
			m.Path = p
		case fieldInterface:
			m.Interface, err = d.str()
		case fieldMember:
			m.Member, err = d.str()
		case fieldErrorName:
			m.ErrorName, err = d.str()
		case fieldReplySerial:
			m.ReplySerial, err = d.u32()
		case fieldDestination:
			m.Destination, err = d.str()
		case fieldSender:
			m.Sender, err = d.str()
		case fieldSignature:
			m.Signature, err = d.signature()
		case fieldUnixFDs:
			var n uint32
			n, err = d.u32()
			m.nfds = int(n)
			if n > 1<<16 {
				err = malformed("message announces %d file descriptors", n)
			}
		default:
			_, err = d.dyn(string(vsig))
		}
		if err != nil {
			return nil, err
		}
		if d.pos > fieldsEnd {
			return nil, malformed("header field %d runs past the end of the field array", code)
		}
	}
	d.buf, d.pos = data[:total-bodyLen], fieldsEnd
	if err := d.pad(8); err != nil {
		return nil, err
	}
	if d.pos != total-bodyLen {
		return nil, malformed("header padding does not end at the body")
	}
	if err := m.checkFields(); err != nil {
		return nil, err
	}
	body := data[total-bodyLen:]
	if m.Signature == "" && len(body) > 0 {
		return nil, malformed("a body of %d bytes without a signature", len(body))
	}
	if m.Signature != "" {
		m.Body, err = DecodeDynamic(order, m.Signature, body)
		if err != nil {
			return nil, err
		}
		m.raw = append([]byte{}, body...)
	}
	return m, nil
}

// checkFields applies the per-type required fields and the name syntax to a
// parsed header, wrapping failures in [ErrMalformed].
func (m *Message) checkFields() error {
	if m.Type > TypeSignal {
		return nil // unknown types are to be ignored by the receiver, not rejected
	}
	if err := m.validate(); err != nil {
		return malformed("%v", err)
	}
	return nil
}

// fieldType is the variant signature the specification fixes for a known
// header field, or "" for a code this package does not know.
func fieldType(code byte) Signature {
	switch code {
	case fieldPath:
		return "o"
	case fieldInterface, fieldMember, fieldErrorName, fieldDestination, fieldSender:
		return "s"
	case fieldReplySerial, fieldUnixFDs:
		return "u"
	case fieldSignature:
		return "g"
	}
	return ""
}
