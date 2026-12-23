// Package pulsetest is a stand-in sound server for tests: it speaks as much of
// the protocol as a playing client needs and makes no sound.
package pulsetest

import (
	"encoding/binary"
	"io"
	"math"
	"net"
	"path/filepath"
	"sync"
	"testing"
)

// Server records what its clients send. It asks for Window bytes when a stream
// is made and no more unless Request is called.
type Server struct {
	Socket string
	// Window, in bytes, is what a new stream is asked for.
	Window uint32
	// Silent stops replies, as a server that hangs.
	Silent bool

	mu       sync.Mutex
	commands []uint32
	samples  []float32
	conns    []net.Conn
	bodies   map[uint32][]byte
}

// Start serves until the test ends.
func Start(t testing.TB, window uint32) *Server {
	s := &Server{Socket: filepath.Join(t.TempDir(), "s"), Window: window, bodies: map[uint32][]byte{}}
	l, err := net.Listen("unix", s.Socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close(); s.Drop() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			s.mu.Lock()
			s.conns = append(s.conns, c)
			s.mu.Unlock()
			go s.serve(c)
		}
	}()
	return s
}

// Drop closes every connection, as a server that dies.
func (s *Server) Drop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.conns {
		c.Close()
	}
	s.conns = nil
}

// Commands lists the numbers of the commands received, in order.
func (s *Server) Commands() []uint32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]uint32(nil), s.commands...)
}

// Body is what followed the command and tag of the last message with this
// command number.
func (s *Server) Body(command uint32) []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.bodies[command]
}

// Samples is all the sound received.
func (s *Server) Samples() []float32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]float32(nil), s.samples...)
}

func u32(b []byte, v uint32) []byte { return binary.BigEndian.AppendUint32(append(b, 'L'), v) }

func send(c net.Conn, command, tag uint32, body []byte) {
	p := append(u32(u32(nil, command), tag), body...)
	h := make([]byte, 20)
	binary.BigEndian.PutUint32(h, uint32(len(p)))
	binary.BigEndian.PutUint32(h[4:], math.MaxUint32)
	c.Write(append(h, p...))
}

// Request asks every client for n more bytes.
func (s *Server) Request(n uint32) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.conns {
		send(c, 61, math.MaxUint32, u32(u32(nil, 0), n))
	}
}

func (s *Server) serve(c net.Conn) {
	for {
		var h [20]byte
		if _, err := io.ReadFull(c, h[:]); err != nil {
			return
		}
		n := binary.BigEndian.Uint32(h[:])
		if n > 1<<20 {
			return
		}
		p := make([]byte, n)
		if _, err := io.ReadFull(c, p); err != nil {
			return
		}
		s.mu.Lock()
		if binary.BigEndian.Uint32(h[4:]) != math.MaxUint32 {
			for i := 0; i+4 <= len(p); i += 4 {
				s.samples = append(s.samples, math.Float32frombits(binary.LittleEndian.Uint32(p[i:])))
			}
			s.mu.Unlock()
			continue
		}
		if len(p) < 10 {
			s.mu.Unlock()
			return
		}
		command, tag := binary.BigEndian.Uint32(p[1:]), binary.BigEndian.Uint32(p[6:])
		s.commands = append(s.commands, command)
		s.bodies[command] = p[10:]
		frames := len(s.samples) / 2
		silent := s.Silent
		s.mu.Unlock()
		if silent {
			continue
		}
		var body []byte
		switch command {
		case 8: // authenticate: the protocol version
			body = u32(nil, 35)
		case 3: // create a stream: channel, index, bytes wanted
			body = u32(u32(u32(nil, 0), 7), s.Window)
		case 14: // latency of a stereo stream: 10 ms in the device, all read, nothing queued
			body = binary.BigEndian.AppendUint64(append(body, 'U'), 10000)
			body = binary.BigEndian.AppendUint64(append(body, 'U'), 0)
			body = append(body, '1', 'T', 0, 0, 0, 0, 0, 0, 0, 0, 'T', 0, 0, 0, 0, 0, 0, 0, 0)
			body = binary.BigEndian.AppendUint64(append(body, 'r'), uint64(frames*8))
			body = binary.BigEndian.AppendUint64(append(body, 'r'), uint64(frames*8))
		}
		send(c, 2, tag, body)
	}
}
