//go:build linux && (amd64 || arm64 || riscv64 || loong64)

package linux

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"
)

// ioctl calls the request on fd with buf as its argument. buf must be exactly
// the size the request number encodes: the kernel reads or writes that many
// bytes at the pointer, so a shorter buffer would be overrun. The buffer is
// pinned for the call.
func ioctl(fd uintptr, req uint32, buf []byte) error {
	if len(buf) == 0 || len(buf) != reqSize(req) {
		return fmt.Errorf("linux: ioctl %#x wants a %d byte buffer, got %d", req, reqSize(req), len(buf))
	}
	var pin runtime.Pinner
	pin.Pin(&buf[0])
	defer pin.Unpin()
	for {
		_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, uintptr(req), uintptr(unsafe.Pointer(&buf[0])))
		if errno == syscall.EINTR {
			continue
		}
		runtime.KeepAlive(buf)
		if errno != 0 {
			return errno
		}
		return nil
	}
}
