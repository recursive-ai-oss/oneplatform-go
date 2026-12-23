//go:build !unix

package x11

import (
	"net"
	"os"
)

// fdConn is a stream that can carry file descriptors; only Unix platforms have them.
type fdConn interface {
	ReadMsgUnix(b, oob []byte) (n, oobn, flags int, addr *net.UnixAddr, err error)
	WriteMsgUnix(b, oob []byte, addr *net.UnixAddr) (n, oobn int, err error)
}

func (c *Conn) readInto(s *stream, p []byte) (int, error) { return c.rw.Read(p) }

func (c *Conn) writeFDs(b []byte, files []*os.File) (int, error) { return 0, ErrNoFDPassing }
