package pulse

import (
	"bytes"
	"sync"
	"testing"
)

func FuzzReadControl(f *testing.F) {
	f.Add([]byte("\x00\x00\x00\x0a\xff\xff\xff\xff\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00L\x00\x00\x00\x02L\x00\x00\x00\x01"))
	f.Fuzz(func(t *testing.T, b []byte) {
		p, err := readControl(bytes.NewReader(b))
		if err == nil && len(p) > maxControl {
			t.Fatal(len(p))
		}
	})
}

// FuzzMessage feeds a control message to the client and, as the answer to a
// latency request, to the timing decoder.
func FuzzMessage(f *testing.F) {
	var m writer
	m.u32(cmdRequest)
	m.u32(0xffffffff)
	m.u32(0)
	m.u32(4096)
	f.Add([]byte(m))
	f.Add([]byte("L\x00\x00\x00\x02L\x00\x00\x00\x01U\x00\x00\x00\x00\x00\x00\x27\x10U\x00\x00\x00\x00\x00\x00\x00\x001T\x00\x00\x00\x00\x00\x00\x00\x00T\x00\x00\x00\x00\x00\x00\x00\x00r\x00\x00\x00\x00\x00\x00\x10\x00r\x00\x00\x00\x00\x00\x00\x00\x00"))
	f.Fuzz(func(t *testing.T, b []byte) {
		s := &Stream{rate: 48000, frameBytes: 8, sent: 48000, pending: map[uint32]func(answer){}, failed: ErrDisconnected}
		s.room = sync.NewCond(&s.mu)
		s.pending[1] = func(a answer) { s.timing(a, 48000, 0) }
		s.handle(b)
		if s.wanted < 0 || s.wanted > maxRequest || s.heard < 0 || s.heard > 48000 {
			t.Fatal(s.wanted, s.heard)
		}
	})
}
