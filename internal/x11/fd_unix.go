//go:build unix

package x11

import (
	"net"
	"os"
	"syscall"
)

// fdConn is a stream that can carry file descriptors (a *net.UnixConn).
type fdConn interface {
	ReadMsgUnix(b, oob []byte) (n, oobn, flags int, addr *net.UnixAddr, err error)
	WriteMsgUnix(b, oob []byte, addr *net.UnixAddr) (n, oobn int, err error)
}

var oobSize = syscall.CmsgSpace(4 * 16)

// readInto reads from the connection, collecting descriptors that arrive
// with the data (SCM_RIGHTS).
func (c *Conn) readInto(s *stream, p []byte) (int, error) {
	if c.fdc == nil {
		return c.rw.Read(p)
	}
	if s.oob == nil {
		s.oob = make([]byte, oobSize)
	}
	oob := s.oob
	n, oobn, _, _, err := c.fdc.ReadMsgUnix(p, oob)
	if oobn > 0 {
		msgs, perr := syscall.ParseSocketControlMessage(oob[:oobn])
		if perr == nil {
			for _, m := range msgs {
				fds, ferr := syscall.ParseUnixRights(&m)
				if ferr != nil {
					continue
				}
				for _, fd := range fds {
					syscall.CloseOnExec(fd)
					s.addFD(os.NewFile(uintptr(fd), "x11-fd"))
				}
			}
		}
	}
	return n, err
}

// writeFDs writes b with the descriptors attached to its first byte and
// returns how many bytes were written.
func (c *Conn) writeFDs(b []byte, files []*os.File) (int, error) {
	if c.fdc == nil {
		return 0, ErrNoFDPassing
	}
	fds := make([]int, 0, len(files))
	for _, f := range files {
		rc, err := f.SyscallConn()
		if err != nil {
			return 0, err
		}
		if err := rc.Control(func(fd uintptr) { fds = append(fds, int(fd)) }); err != nil {
			return 0, err
		}
	}
	n, _, err := c.fdc.WriteMsgUnix(b, syscall.UnixRights(fds...), nil)
	keepAlive(files) // the descriptors must stay open until the kernel has duplicated them
	return n, err
}
