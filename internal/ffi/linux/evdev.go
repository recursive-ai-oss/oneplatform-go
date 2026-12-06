package linux

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"syscall"
)

// ErrUnsupported is returned on targets without the evdev ioctls.
var ErrUnsupported = errors.New("linux evdev ioctls are not supported on this target")

// ioctl direction bits of the generic encoding.
const (
	dirWrite = 1
	dirRead  = 2
)

// ioc builds a request number: _IOC(dir, type, nr, size).
func ioc(dir, typ, nr, size uint32) uint32 { return dir<<30 | size<<16 | typ<<8 | nr }

// reqSize is the size field of a request number.
func reqSize(req uint32) int { return int(req >> 16 & 0x3fff) }

const evdevType = 'E'

// Event and code constants from linux/input-event-codes.h.
const (
	evSyn = 0x00
	evKey = 0x01
	evAbs = 0x03
	evFF  = 0x15

	keyMax = 0x2ff
	absMax = 0x3f
	ffMax  = 0x7f

	ffRumble = 0x50
)

// Struct sizes the requests encode (64-bit Linux).
const (
	absInfoSize  = 24
	ffEffectSize = 48
	inputIDSize  = 8
)

// AbsInfo is one absolute axis as the kernel describes it (struct
// input_absinfo).
type AbsInfo struct {
	Code                                    uint16
	Value, Min, Max, Fuzz, Flat, Resolution int32
}

// Caps is what the kernel says about an input device.
type Caps struct {
	Name                          string
	Bus, Vendor, Product, Version uint16
	// Keys are the EV_KEY codes the device has, ascending.
	Keys []uint16
	// Abs are the EV_ABS axes the device has, ascending by code.
	Abs []AbsInfo
	// Rumble reports force feedback with the FF_RUMBLE effect.
	Rumble bool
}

// control runs f with the file's descriptor kept valid.
func control(f *os.File, fn func(fd uintptr) error) error {
	sc, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var ferr error
	if err := sc.Control(func(fd uintptr) { ferr = fn(fd) }); err != nil {
		return err
	}
	return ferr
}

func bit(b []byte, n int) bool { return n>>3 < len(b) && b[n>>3]&(1<<(n&7)) != 0 }

// getBits reads the capability bitmap for event type ev (0 for the types the
// device supports).
func getBits(fd uintptr, ev, nbits int) ([]byte, error) {
	buf := make([]byte, nbits/8+1)
	if err := ioctl(fd, ioc(dirRead, evdevType, uint32(0x20+ev), uint32(len(buf))), buf); err != nil {
		return nil, err
	}
	return buf, nil
}

// ReadCaps reads a device's identity, buttons, axes and rumble support.
func ReadCaps(f *os.File) (Caps, error) {
	var c Caps
	err := control(f, func(fd uintptr) error {
		id := make([]byte, inputIDSize)
		if err := ioctl(fd, ioc(dirRead, evdevType, 0x02, inputIDSize), id); err != nil {
			return fmt.Errorf("EVIOCGID: %w", err)
		}
		c.Bus, c.Vendor = binary.LittleEndian.Uint16(id), binary.LittleEndian.Uint16(id[2:])
		c.Product, c.Version = binary.LittleEndian.Uint16(id[4:]), binary.LittleEndian.Uint16(id[6:])
		name := make([]byte, 256)
		if err := ioctl(fd, ioc(dirRead, evdevType, 0x06, uint32(len(name))), name); err == nil {
			n := 0
			for n < len(name) && name[n] != 0 {
				n++
			}
			c.Name = string(name[:n])
		}
		types, err := getBits(fd, 0, 0x1f)
		if err != nil {
			return fmt.Errorf("EVIOCGBIT: %w", err)
		}
		if bit(types, evKey) {
			kb, err := getBits(fd, evKey, keyMax)
			if err != nil {
				return fmt.Errorf("EVIOCGBIT(EV_KEY): %w", err)
			}
			for k := 0; k <= keyMax; k++ {
				if bit(kb, k) {
					c.Keys = append(c.Keys, uint16(k))
				}
			}
		}
		if bit(types, evAbs) {
			ab, err := getBits(fd, evAbs, absMax)
			if err != nil {
				return fmt.Errorf("EVIOCGBIT(EV_ABS): %w", err)
			}
			for a := 0; a <= absMax; a++ {
				if !bit(ab, a) {
					continue
				}
				info := make([]byte, absInfoSize)
				if err := ioctl(fd, ioc(dirRead, evdevType, uint32(0x40+a), absInfoSize), info); err != nil {
					return fmt.Errorf("EVIOCGABS(%d): %w", a, err)
				}
				c.Abs = append(c.Abs, decodeAbs(uint16(a), info))
			}
		}
		if bit(types, evFF) {
			fb, err := getBits(fd, evFF, ffMax)
			if err == nil {
				c.Rumble = bit(fb, ffRumble)
			}
		}
		return nil
	})
	return c, err
}

// decodeAbs reads a struct input_absinfo: value, minimum, maximum, fuzz, flat,
// resolution, each an s32.
func decodeAbs(code uint16, b []byte) AbsInfo {
	r := func(i int) int32 { return int32(binary.LittleEndian.Uint32(b[i*4:])) }
	return AbsInfo{Code: code, Value: r(0), Min: r(1), Max: r(2), Fuzz: r(3), Flat: r(4), Resolution: r(5)}
}

// KeysDown returns the EV_KEY codes that are held right now, to resynchronise
// after the kernel dropped events.
func KeysDown(f *os.File) ([]uint16, error) {
	var down []uint16
	err := control(f, func(fd uintptr) error {
		buf := make([]byte, keyMax/8+1)
		if err := ioctl(fd, ioc(dirRead, evdevType, 0x18, uint32(len(buf))), buf); err != nil {
			return err
		}
		for k := 0; k <= keyMax; k++ {
			if bit(buf, k) {
				down = append(down, uint16(k))
			}
		}
		return nil
	})
	return down, err
}

// AbsValue reads one axis's current value.
func AbsValue(f *os.File, code uint16) (int32, error) {
	var v int32
	err := control(f, func(fd uintptr) error {
		if code > absMax {
			return syscall.EINVAL
		}
		info := make([]byte, absInfoSize)
		if err := ioctl(fd, ioc(dirRead, evdevType, uint32(0x40)+uint32(code), absInfoSize), info); err != nil {
			return err
		}
		v = decodeAbs(code, info).Value
		return nil
	})
	return v, err
}

// RumbleEffect encodes a struct ff_effect for a rumble effect: type FF_RUMBLE,
// the given id (-1 asks the kernel for a new one), a replay length in
// milliseconds, and the strong (low-frequency) and weak (high-frequency)
// motor magnitudes.
func RumbleEffect(id int16, strong, weak, lengthMS uint16) []byte {
	b := make([]byte, ffEffectSize)
	le := binary.LittleEndian
	le.PutUint16(b[0:], ffRumble)
	le.PutUint16(b[2:], uint16(id))
	// direction (b[4:6]) and trigger (b[6:10]) stay zero: no button starts it.
	le.PutUint16(b[10:], lengthMS) // replay.length
	// replay.delay (b[12:14]) is zero; the union starts at the next 8-byte boundary.
	le.PutUint16(b[16:], strong)
	le.PutUint16(b[18:], weak)
	return b
}

// UploadRumble uploads a rumble effect (EVIOCSFF) and returns the effect id
// the kernel assigned, or id again when replacing one.
func UploadRumble(f *os.File, id int16, strong, weak, lengthMS uint16) (int16, error) {
	buf := RumbleEffect(id, strong, weak, lengthMS)
	err := control(f, func(fd uintptr) error {
		return ioctl(fd, ioc(dirWrite, evdevType, 0x80, ffEffectSize), buf)
	})
	if err != nil {
		return 0, err
	}
	return int16(binary.LittleEndian.Uint16(buf[2:])), nil
}

// EraseEffect removes an uploaded effect (EVIOCRMFF).
func EraseEffect(f *os.File, id int16) error {
	buf := make([]byte, 4)
	binary.LittleEndian.PutUint32(buf, uint32(int32(id)))
	return control(f, func(fd uintptr) error {
		return ioctl(fd, ioc(dirWrite, evdevType, 0x81, 4), buf)
	})
}

// PlayRecord encodes the input_event that starts (count 1) or stops (0) an
// uploaded effect: written to the device it plays the effect.
func PlayRecord(id int16, count int32) []byte {
	b := make([]byte, 24)
	le := binary.LittleEndian
	le.PutUint16(b[16:], evFF)
	le.PutUint16(b[18:], uint16(id))
	le.PutUint32(b[20:], uint32(count))
	return b
}
