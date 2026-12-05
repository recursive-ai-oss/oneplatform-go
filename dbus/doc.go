// Package dbus is a D-Bus client written from the D-Bus specification, in pure Go.
//
// It has two layers. The low layer is the wire format: [Signature] and the type
// system, [Message] with [Message.Marshal] and [Unmarshal] in both byte orders,
// [FrameLength] for stream framing, and the value encoder and decoder behind
// them. Nothing in the low layer touches a socket, so it serves tests, fuzzers
// and tools that read recorded traffic.
//
// The happy path is built on it: [Dial], [DialSession] and [DialSystem] connect
// to a bus over a unix socket, authenticate with SASL EXTERNAL (ANONYMOUS on
// request), negotiate unix file descriptor passing and say Hello. A [Conn]
// then makes method calls with a [context.Context] ([Conn.Call], [Object.Call]),
// subscribes to signals with match rules ([Conn.Subscribe]), owns bus names
// ([Conn.RequestName]) and serves objects ([Conn.Export]) with introspection,
// properties and peer methods answered by the connection.
//
// # Values
//
// Go values map to D-Bus types by their Go type: byte y, bool b, int16 n,
// uint16 q, int32 i, uint32 u, int64 x, uint64 t, float64 d, string s,
// [ObjectPath] o, [Signature] g, [UnixFD] h, [Variant] v, slices a, maps
// a{kv} and Go structs (their exported fields, in order). [Struct] and []any
// stand for a structure and [DictEntry] for one dictionary entry when a
// signature is given explicitly. Decoding into any (or a [Variant]) produces
// the same dynamic forms: arrays as []any (ay as []byte), dictionaries as
// []DictEntry in wire order, structures as [Struct].
//
// # Threading
//
// A Conn is safe for concurrent use. One goroutine reads the socket; signal
// handlers and exported methods run on a second goroutine in arrival order, or
// are handed to the function set with [Conn.SetDispatcher] so an application
// can run them on its UI thread. Replies to calls never go through the
// dispatcher.
//
// # Untrusted input
//
// Every length, count and depth read from the wire is checked before use:
// messages are limited to 128 MiB (a [Conn] defaults to the 32 MiB the
// reference bus enforces), arrays to 64 MiB and nesting to 32 arrays, 32
// structures and 64 containers in all. Malformed input is an error wrapping
// [ErrMalformed], never a panic.
package dbus
