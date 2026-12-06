//go:build linux

package gamepad

import (
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"

	linuxffi "recursiveai.org/go/oneplatform/internal/ffi/linux"
)

// backend reads /dev/input/event* devices and watches the directory for
// devices that appear (inotify; udev sets a device's permissions a moment
// after the node exists, so attribute changes trigger another try).
type backend struct {
	mu     sync.Mutex
	open   map[string]bool // device file names being read
	skip   map[string]bool // devices that are not gamepads
	watch  *os.File
	files  map[string]*os.File
	stop   chan struct{}
	wg     sync.WaitGroup
	closed bool
}

func (m *Manager) startBackend() error {
	b := &m.back
	b.open, b.skip, b.files = map[string]bool{}, map[string]bool{}, map[string]*os.File{}
	b.stop = make(chan struct{})
	if _, err := os.Stat(m.cfg.dir); err != nil {
		// No device directory (a container without /dev/input): no gamepads.
		return nil
	}
	fd, err := syscall.InotifyInit1(syscall.IN_CLOEXEC | syscall.IN_NONBLOCK)
	if err != nil {
		return err
	}
	if _, err := syscall.InotifyAddWatch(fd, m.cfg.dir, syscall.IN_CREATE|syscall.IN_ATTRIB|syscall.IN_MOVED_TO); err != nil {
		syscall.Close(fd)
		return err
	}
	b.watch = os.NewFile(uintptr(fd), "inotify")
	b.wg.Add(1)
	go m.watchLoop()
	m.scan()
	return nil
}

func (m *Manager) stopBackend() error {
	b := &m.back
	b.mu.Lock()
	b.closed = true
	files := make([]*os.File, 0, len(b.files))
	for _, f := range b.files {
		files = append(files, f)
	}
	b.mu.Unlock()
	close(b.stop)
	if b.watch != nil {
		b.watch.Close()
	}
	for _, f := range files {
		f.Close() // ends the device's reader
	}
	b.wg.Wait()
	return nil
}

func (m *Manager) rescan() {
	b := &m.back
	b.mu.Lock()
	clear(b.skip)
	b.mu.Unlock()
	m.scan()
}

func (m *Manager) scan() {
	ents, err := os.ReadDir(m.cfg.dir)
	if err != nil {
		return
	}
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), "event") {
			m.tryOpen(e.Name())
		}
	}
}

// watchLoop reads inotify events: struct inotify_event is wd s32, mask u32,
// cookie u32, len u32 and then len bytes of NUL-padded name.
func (m *Manager) watchLoop() {
	defer m.back.wg.Done()
	buf := make([]byte, 4096)
	for {
		n, err := m.back.watch.Read(buf)
		if err != nil {
			return
		}
		for off := 0; off+16 <= n; {
			l := int(binary.LittleEndian.Uint32(buf[off+12:]))
			if l < 0 || off+16+l > n {
				break
			}
			name := string(buf[off+16 : off+16+l])
			if i := strings.IndexByte(name, 0); i >= 0 {
				name = name[:i]
			}
			off += 16 + l
			if strings.HasPrefix(name, "event") {
				m.tryOpen(name)
			}
		}
	}
}

// isGamepad says whether a device is a gamepad or joystick: it has buttons in
// the joystick, gamepad or d-pad ranges and absolute axes (or d-pad buttons).
// Mice, keyboards and touchpads have none of those buttons.
func isGamepad(c linuxffi.Caps) bool {
	hasBtn, hasDPad := false, false
	for _, k := range c.Keys {
		switch {
		case k >= btnJoystick && k <= 0x13f:
			hasBtn = true
		case k >= btnDPadUp && k <= btnDPadRight:
			hasBtn, hasDPad = true, true
		}
	}
	return hasBtn && (len(c.Abs) > 0 || hasDPad)
}

func (m *Manager) tryOpen(name string) {
	b := &m.back
	b.mu.Lock()
	if b.closed || b.open[name] || b.skip[name] {
		b.mu.Unlock()
		return
	}
	b.open[name] = true // claimed; released below if this turns out not to work
	b.mu.Unlock()
	ok := false
	defer func() {
		if !ok {
			b.mu.Lock()
			delete(b.open, name)
			b.mu.Unlock()
		}
	}()
	path := filepath.Join(m.cfg.dir, name)
	writable := true
	f, err := os.OpenFile(path, os.O_RDWR|syscall.O_NONBLOCK, 0)
	if err != nil {
		writable = false
		f, err = os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	}
	if err != nil {
		return // permissions arrive with an attribute change, or on Rescan
	}
	caps, err := linuxffi.ReadCaps(f)
	if err != nil || !isGamepad(caps) {
		f.Close()
		if err == nil || errors.Is(err, linuxffi.ErrUnsupported) {
			b.mu.Lock()
			b.skip[name] = true
			b.mu.Unlock()
		}
		return
	}
	info := EvdevInfo{Name: caps.Name, Bus: caps.Bus, Vendor: caps.Vendor, Product: caps.Product, Version: caps.Version,
		Keys: caps.Keys, CanRumble: caps.Rumble && writable}
	for _, a := range caps.Abs {
		info.Abs = append(info.Abs, EvdevAxis{Code: a.Code, Min: a.Min, Max: a.Max, Value: a.Value})
	}
	mapping := m.lookup(info.GUID())
	evd := NewEvdev(info, mapping, m.cfg.dz)
	dev := &device{name: caps.Name, closer: f}
	if info.CanRumble {
		dev.rum = &fileRumbler{f: f, id: -1}
	}
	// Buttons already held when the device was opened.
	if down, err := linuxffi.KeysDown(f); err == nil {
		for _, k := range down {
			evd.Feed(EvdevEvent{Type: evKey, Code: k, Value: 1})
		}
		evd.Feed(EvdevEvent{Type: evSyn, Code: synReport})
	}
	id, attached := m.attach(dev, evd.Mapped())
	if !attached {
		f.Close()
		return
	}
	ok = true
	b.mu.Lock()
	b.files[name] = f
	b.wg.Add(1)
	b.mu.Unlock()
	m.update(id, evd.State())
	go m.pump(name, f, id, evd)
}

// pump reads one device until it goes away or the manager closes.
func (m *Manager) pump(name string, f *os.File, id PadID, evd *Evdev) {
	b := &m.back
	defer b.wg.Done()
	defer func() {
		f.Close()
		b.mu.Lock()
		delete(b.open, name)
		delete(b.files, name)
		b.mu.Unlock()
		m.detach(id)
	}()
	buf := make([]byte, EvdevRecordSize*64)
	dropped := false
	for {
		n, err := f.Read(buf)
		if err != nil {
			if errors.Is(err, syscall.EINTR) || errors.Is(err, syscall.EAGAIN) {
				continue
			}
			return
		}
		evs, _ := ParseEvdevEvents(buf[:n])
		changed := false
		for _, ev := range evs {
			if ev.Type == evSyn && ev.Code == synDropped {
				dropped = true
			}
			if len(evd.Feed(ev)) > 0 {
				changed = true
			}
			if ev.Type == evSyn && ev.Code == synReport && dropped {
				// The kernel lost events: read the device's real state back.
				dropped = false
				if resync(f, evd) {
					changed = true
				}
			}
		}
		if changed {
			m.update(id, evd.State())
		}
	}
}

// resync feeds the device's current buttons and axes as one packet and reports
// whether the state changed.
func resync(f *os.File, evd *Evdev) bool {
	down, err := linuxffi.KeysDown(f)
	if err != nil {
		return false
	}
	for _, k := range evd.keyCodes() {
		evd.Feed(EvdevEvent{Type: evKey, Code: k, Value: b2i(slices.Contains(down, k))})
	}
	for _, a := range evd.absCodes() {
		if v, err := linuxffi.AbsValue(f, a); err == nil {
			evd.Feed(EvdevEvent{Type: evAbs, Code: a, Value: v})
		}
	}
	return len(evd.Feed(EvdevEvent{Type: evSyn, Code: synReport})) > 0
}

func b2i(b bool) int32 {
	if b {
		return 1
	}
	return 0
}

// fileRumbler plays rumble effects through the device file.
type fileRumbler struct {
	mu sync.Mutex
	f  *os.File
	id int16
}

func (r *fileRumbler) rumble(strong, weak, lengthMS uint16) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	id, err := linuxffi.UploadRumble(r.f, r.id, strong, weak, lengthMS)
	if err != nil {
		return err
	}
	r.id = id
	_, err = r.f.Write(linuxffi.PlayRecord(id, 1))
	return err
}

var _ io.Closer = (*os.File)(nil)
