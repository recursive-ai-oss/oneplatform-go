//go:build unix

package dbus

import (
	"fmt"
	"net"
	"os"
	"runtime"
	"syscall"
)

const fdSupported = true

// maxQueuedFDs bounds descriptors received but not yet claimed by a message.
const maxQueuedFDs = 1024

// fdRecv reads from a unix socket and collects the descriptors that arrive as
// SCM_RIGHTS ancillary data.
type fdRecv struct {
	uc  *net.UnixConn
	oob []byte
	fds []int
}

func newFDRecv(c net.Conn) *fdRecv {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return nil
	}
	return &fdRecv{uc: uc, oob: make([]byte, syscall.CmsgSpace(4*253))}
}

func (r *fdRecv) Read(p []byte) (int, error) {
	n, oobn, flags, _, err := r.uc.ReadMsgUnix(p, r.oob)
	if n < 0 {
		n = 0 // ReadMsgUnix reports -1 with an error; io.Reader wants 0
	}
	if oobn > 0 {
		msgs, perr := syscall.ParseSocketControlMessage(r.oob[:oobn])
		if perr == nil {
			for _, m := range msgs {
				if fds, e := syscall.ParseUnixRights(&m); e == nil {
					r.fds = append(r.fds, fds...)
				}
			}
		}
	}
	if flags&syscall.MSG_CTRUNC != 0 {
		r.closeAll()
		return n, fmt.Errorf("%w: ancillary data truncated", ErrMalformed)
	}
	if len(r.fds) > maxQueuedFDs {
		r.closeAll()
		return n, fmt.Errorf("%w: more than %d unclaimed file descriptors", ErrMalformed, maxQueuedFDs)
	}
	return n, err
}

// take removes n descriptors from the front of the queue as files.
func (r *fdRecv) take(n int) ([]*os.File, error) {
	if n > len(r.fds) {
		return nil, malformed("message announces %d file descriptors, %d arrived", n, len(r.fds))
	}
	files := make([]*os.File, n)
	for i := range files {
		files[i] = os.NewFile(uintptr(r.fds[i]), "dbus-fd")
	}
	r.fds = r.fds[n:]
	return files, nil
}

func (r *fdRecv) closeAll() {
	for _, fd := range r.fds {
		syscall.Close(fd)
	}
	r.fds = nil
}

// writeWithFDs sends b with the descriptors of files attached to its first
// byte.
func writeWithFDs(c net.Conn, b []byte, files []*os.File) error {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return fmt.Errorf("%w: file descriptors need a unix socket", ErrUnsupported)
	}
	fds := make([]int, 0, len(files))
	for _, f := range files {
		sc, err := f.SyscallConn()
		if err != nil {
			return err
		}
		if err := sc.Control(func(fd uintptr) { fds = append(fds, int(fd)) }); err != nil {
			return err
		}
	}
	n, _, err := uc.WriteMsgUnix(b, syscall.UnixRights(fds...), nil)
	runtime.KeepAlive(files) // the descriptors must stay open until the send returned
	if err != nil {
		return err
	}
	for n < len(b) {
		m, err := uc.Write(b[n:])
		if err != nil {
			return err
		}
		n += m
	}
	return nil
}
