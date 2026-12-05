//go:build !unix

package dbus

import (
	"net"
	"os"
)

const fdSupported = false

type fdRecv struct{}

func newFDRecv(net.Conn) *fdRecv { return nil }

func (r *fdRecv) Read([]byte) (int, error) { return 0, ErrUnsupported }

func (r *fdRecv) take(n int) ([]*os.File, error) { return nil, ErrUnsupported }

func (r *fdRecv) closeAll() {}

func writeWithFDs(net.Conn, []byte, []*os.File) error { return ErrUnsupported }
