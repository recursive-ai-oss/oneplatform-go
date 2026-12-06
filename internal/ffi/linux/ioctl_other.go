//go:build !(linux && (amd64 || arm64 || riscv64 || loong64))

package linux

func ioctl(fd uintptr, req uint32, buf []byte) error { return ErrUnsupported }
