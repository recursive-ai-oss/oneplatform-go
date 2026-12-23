package mobile

import (
	"encoding/binary"
	"io"
	"math"
	"testing"
)

// A callback that arrives while a call is in progress is served before the
// call's result, and each callback gets its own return value.
func TestPortNestedCallback(t *testing.T) {
	evR, evW := io.Pipe()
	cmdR, cmdW := io.Pipe()
	var seen []int
	var p *Port
	p = NewPort(evR, cmdW, func(e Event) uintptr {
		seen = append(seen, e.Kind)
		if e.Kind == 1 {
			v := p.Call(0x1000, []uintptr{e.Args[0]}, []float64{0.5})
			return v.R + uintptr(v.F0)
		}
		return 7
	})
	done := make(chan error)
	go func() { done <- p.Serve() }()

	send := func(kind int, words ...uint64) {
		var b [MessageSize]byte
		binary.LittleEndian.PutUint64(b[:], uint64(kind))
		for i, w := range words {
			binary.LittleEndian.PutUint64(b[8+8*i:], w)
		}
		if _, err := evW.Write(b[:]); err != nil {
			t.Fatal(err)
		}
	}
	recv := func() []uint64 {
		var b [CommandSize]byte
		if _, err := io.ReadFull(cmdR, b[:]); err != nil {
			t.Fatal(err)
		}
		w := make([]uint64, CommandSize/8)
		for i := range w {
			w[i] = binary.LittleEndian.Uint64(b[8*i:])
		}
		return w
	}

	send(1, 42)
	if c := recv(); c[0] != opCall || c[1] != 0x1000 || c[2] != 42 || c[10] != math.Float64bits(0.5) {
		t.Fatalf("call command = %v", c)
	}
	send(2) // a callback from inside the called function
	if c := recv(); c[0] != opReturn || c[1] != 7 {
		t.Fatalf("nested return = %v", c)
	}
	send(Result, 40, math.Float64bits(2))
	if c := recv(); c[0] != opReturn || c[1] != 42 {
		t.Fatalf("outer return = %v", c)
	}
	evW.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if len(seen) != 2 || seen[0] != 1 || seen[1] != 2 {
		t.Fatalf("callbacks = %v", seen)
	}
}

// The cost of one C call through a port, without the platform thread: two
// encodes, two decodes and two pipe transfers.
func BenchmarkPortCall(b *testing.B) {
	evR, evW := io.Pipe()
	cmdR, cmdW := io.Pipe()
	defer evW.Close()
	defer cmdR.Close()
	go func() {
		var command [CommandSize]byte
		var result [MessageSize]byte
		binary.LittleEndian.PutUint64(result[:], ^uint64(0)) // Result
		for {
			if _, err := io.ReadFull(cmdR, command[:]); err != nil {
				return
			}
			if _, err := evW.Write(result[:]); err != nil {
				return
			}
		}
	}()
	p := NewPort(evR, cmdW, nil)
	b.ReportAllocs()
	for b.Loop() {
		p.Call(1, nil, nil)
	}
}
