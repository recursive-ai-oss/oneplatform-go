// Package x11 is a client for the X Window System protocol, version 11,
// written against the protocol specifications and using no C library.
//
// It has two layers. The low layer is the typed requests, replies, events
// and errors: methods of [Conn] such as [Conn.CreateWindow] and
// [Conn.GetGeometry], extension handles such as [SHM] and [RandR], and the
// escape hatches [Conn.Send] and [Conn.Call] for anything not wrapped. The
// happy path above it is [Dial], which finds the display, reads the
// authorization cookie and returns a [Conn] whose calls take a context.
//
// # Requests, replies, events
//
// Every request is numbered. A request that has a reply blocks until the
// reply arrives or the context ends, and returns a server error as *[Error].
// A request without a reply returns as soon as it is written; if the server
// rejects it, the *[Error] arrives later in the event queue, in order with
// the events, and [Conn.Sync] makes sure everything sent so far has been
// answered. Events are read with [Conn.Next] or [Conn.Poll]; the queue is
// bounded and counts what it had to drop.
//
// A Conn is safe for concurrent use. A goroutine owned by the Conn reads the
// socket, so a slow consumer of events never delays replies.
//
// # Extensions
//
// Extensions are opt-in: [InitSHM], [InitRandR], [InitXInput2], [InitXKB],
// [InitPresent], [InitDRI3] and [InitXFixes] query the server, negotiate a
// version and register the extension's events with the connection. BIG-REQUESTS
// is enabled during Dial when the server has it. Shared memory and DRI3 pass
// file descriptors over the Unix socket (SCM_RIGHTS); on a TCP display they
// fail with [ErrNoFDPassing].
//
// # Untrusted input
//
// Everything from the server is checked before use: counts against the
// bytes that arrived, message sizes against [WithMaxReply], the Xauthority
// file against fixed limits. Malformed data is a *[ProtocolError], never a
// panic.
package x11
