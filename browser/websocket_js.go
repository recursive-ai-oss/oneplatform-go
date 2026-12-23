//go:build js && wasm

package browser

import (
	"sync"
	"syscall/js"
)

// ReadyState is a socket's state, the values of WebSocket.readyState.
type ReadyState int

// The states of a [WebSocket].
const (
	// Connecting means the handshake is under way.
	Connecting ReadyState = 0
	// Open means messages can flow.
	Open ReadyState = 1
	// Closing means a close was started.
	Closing ReadyState = 2
	// Closed means the socket is closed or never opened.
	Closed ReadyState = 3
)

const (
	maxQueuedMessages = 4096
	maxQueuedBytes    = 64 << 20
)

// WebSocket is a browser WebSocket with a polled receive queue, so a program
// that runs its own loop can read messages without callbacks. It is safe for
// concurrent use.
type WebSocket struct {
	ws    js.Value
	funcs []js.Func

	mu      sync.Mutex
	recv    [][]byte
	bytes   int
	dropped int
	state   ReadyState
	code    int
}

// DialWebSocket starts a connection to url (ws: or wss:). It returns at once;
// watch [WebSocket.State]. A URL the browser rejects as malformed is an
// error; a refusal by the server shows as state Closed with code 1006.
func DialWebSocket(url string) (ws *WebSocket, err error) {
	defer func() {
		if r := recover(); r != nil {
			ws, err = nil, jsError(r)
		}
	}()
	s := &WebSocket{}
	s.ws = js.Global().Get("WebSocket").New(url)
	s.ws.Set("binaryType", "arraybuffer")
	add := func(name string, fn func(e js.Value)) {
		f := js.FuncOf(func(_ js.Value, a []js.Value) any {
			fn(a[0])
			return nil
		})
		s.funcs = append(s.funcs, f)
		s.ws.Call("addEventListener", name, f)
	}
	add("open", func(js.Value) { s.set(Open, 0, false) })
	add("close", func(e js.Value) { s.set(Closed, e.Get("code").Int(), true) })
	add("error", func(js.Value) {})
	add("message", func(e js.Value) { s.message(e.Get("data")) })
	return s, nil
}

func jsError(r any) error {
	if e, ok := r.(error); ok {
		return e
	}
	return ErrNotOpen
}

func (s *WebSocket) set(state ReadyState, code int, withCode bool) {
	s.mu.Lock()
	s.state = state
	if withCode {
		s.code = code
	}
	s.mu.Unlock()
}

func (s *WebSocket) message(d js.Value) {
	var b []byte
	if d.Type() == js.TypeString {
		b = []byte(d.String())
	} else {
		arr := js.Global().Get("Uint8Array").New(d)
		b = make([]byte, arr.Get("length").Int())
		js.CopyBytesToGo(b, arr)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.recv) >= maxQueuedMessages || s.bytes+len(b) > maxQueuedBytes {
		s.dropped++
		return
	}
	s.recv = append(s.recv, b)
	s.bytes += len(b)
}

// State returns Connecting, Open, Closing or Closed. It reads the browser's
// value, so a close the page has not yet reported shows too.
func (s *WebSocket) State() ReadyState { return ReadyState(s.ws.Get("readyState").Int()) }

// CloseCode returns the close code once Closed (1000 normal, 1006 when the
// connection failed), and 0 before.
func (s *WebSocket) CloseCode() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.code
}

// Send sends data as one binary message. It returns ErrNotOpen, sending
// nothing, unless the socket is Open.
func (s *WebSocket) Send(data []byte) error {
	if s.State() != Open {
		return ErrNotOpen
	}
	arr := js.Global().Get("Uint8Array").New(len(data))
	js.CopyBytesToJS(arr, data)
	s.ws.Call("send", arr)
	return nil
}

// SendText sends s as one text message.
func (s *WebSocket) SendText(text string) error {
	if s.State() != Open {
		return ErrNotOpen
	}
	s.ws.Call("send", text)
	return nil
}

// Receive removes and returns the oldest received message (text messages as
// UTF-8); ok is false when there is none. At most 4096 messages or 64 MiB
// wait: more are dropped and counted by [WebSocket.Dropped].
func (s *WebSocket) Receive() (msg []byte, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.recv) == 0 {
		return nil, false
	}
	msg = s.recv[0]
	s.recv[0] = nil
	s.recv = s.recv[1:]
	s.bytes -= len(msg)
	return msg, true
}

// Dropped returns how many received messages were discarded because the
// queue was full.
func (s *WebSocket) Dropped() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dropped
}

// Close starts a normal close (code 1000). It is safe to call twice.
func (s *WebSocket) Close() {
	if st := s.State(); st == Connecting || st == Open {
		s.ws.Call("close", 1000)
	}
}
