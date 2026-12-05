//go:build linux

package wayland

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// MappedPool is a wl_shm pool backed by an unlinked file in the runtime
// directory, mapped into the process so the client draws straight into it.
// Using a file and syscall.Mmap needs no memfd system call and no unsafe.
type MappedPool struct {
	// Pool is the protocol object; use Buffer to make buffers from it.
	Pool *ShmPool

	file *os.File
	data []byte
	size int
}

// maxPoolSize is the largest pool wl_shm can name (a signed 32-bit size).
const maxPoolSize = 1<<31 - 1

// NewMappedPool creates a pool of size bytes. The file lives in
// $XDG_RUNTIME_DIR, or /dev/shm when that is unset, and is unlinked at once.
func NewMappedPool(shm *Shm, size int) (*MappedPool, error) {
	if size <= 0 || size > maxPoolSize {
		return nil, fmt.Errorf("wayland: shm pool size %d out of range", size)
	}
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		dir = "/dev/shm"
	}
	f, err := os.CreateTemp(dir, "wayland-shm-*")
	if err != nil {
		return nil, fmt.Errorf("wayland: shm file: %w", err)
	}
	os.Remove(f.Name()) // the open descriptor keeps the contents alive
	if err := f.Truncate(int64(size)); err != nil {
		f.Close()
		return nil, fmt.Errorf("wayland: shm file size: %w", err)
	}
	data, err := mapFile(f, size)
	if err != nil {
		f.Close()
		return nil, err
	}
	return &MappedPool{Pool: shm.CreatePool(f, int32(size)), file: f, data: data, size: size}, nil
}

func mapFile(f *os.File, size int) ([]byte, error) {
	rc, err := f.SyscallConn()
	if err != nil {
		return nil, err
	}
	var data []byte
	var merr error
	if err := rc.Control(func(fd uintptr) {
		data, merr = syscall.Mmap(int(fd), 0, size, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED)
	}); err != nil {
		return nil, err
	}
	if merr != nil {
		return nil, fmt.Errorf("wayland: map shm file: %w", merr)
	}
	return data, nil
}

// Data is the pool's memory. Resize replaces it; do not keep the slice
// across a Resize.
func (p *MappedPool) Data() []byte { return p.data }

// Size is the pool size in bytes.
func (p *MappedPool) Size() int { return p.size }

// Buffer creates a wl_buffer over part of the pool. offset and stride are in
// bytes. The region must lie inside the pool, which the compositor
// enforces with a protocol error and which is checked here first.
func (p *MappedPool) Buffer(offset, width, height, stride int32, format ShmFormat) (*Buffer, error) {
	if offset < 0 || width <= 0 || height <= 0 || stride < width {
		return nil, errors.New("wayland: bad buffer geometry")
	}
	if end := int64(offset) + int64(stride)*int64(height); end > int64(p.size) {
		return nil, fmt.Errorf("wayland: buffer ends at %d, pool is %d bytes", end, p.size)
	}
	return p.Pool.CreateBuffer(offset, width, height, stride, format), nil
}

// Resize grows the pool to size bytes; pools never shrink. The old Data
// slice becomes invalid.
func (p *MappedPool) Resize(size int) error {
	if size <= p.size || size > maxPoolSize {
		return fmt.Errorf("wayland: cannot resize pool from %d to %d", p.size, size)
	}
	if err := p.file.Truncate(int64(size)); err != nil {
		return fmt.Errorf("wayland: grow shm file: %w", err)
	}
	data, err := mapFile(p.file, size)
	if err != nil {
		return err
	}
	syscall.Munmap(p.data)
	p.data, p.size = data, size
	p.Pool.Resize(int32(size))
	return nil
}

// Close destroys the pool object, unmaps the memory and closes the file.
// Buffers made from the pool stay valid until they are destroyed.
func (p *MappedPool) Close() error {
	p.Pool.Destroy()
	var err error
	if p.data != nil {
		err = syscall.Munmap(p.data)
		p.data = nil
	}
	if cerr := p.file.Close(); err == nil {
		err = cerr
	}
	return err
}
