//go:build linux && (amd64 || arm64 || riscv64 || loong64)

package linux

import (
	"encoding/binary"
	"errors"
	"os"
	"syscall"
	"testing"
)

// The request numbers must match linux/input.h: EVIOCSFF is _IOW('E', 0x80, struct ff_effect).
func TestRequestNumbers(t *testing.T) {
	if got := ioc(dirWrite, evdevType, 0x80, ffEffectSize); got != 0x40304580 {
		t.Fatalf("EVIOCSFF = %#x, want 0x40304580", got)
	}
	if got := ioc(dirWrite, evdevType, 0x81, 4); got != 0x40044581 {
		t.Fatalf("EVIOCRMFF = %#x, want 0x40044581", got)
	}
	if reqSize(0x40304580) != 48 {
		t.Fatalf("reqSize = %d", reqSize(0x40304580))
	}
}

func TestIoctlRefusesWrongSize(t *testing.T) {
	f, err := os.Open(os.DevNull)
	if err != nil {
		t.Skip(err)
	}
	defer f.Close()
	for _, n := range []int{0, 1, ffEffectSize - 1, ffEffectSize + 1} {
		err := control(f, func(fd uintptr) error {
			return ioctl(fd, ioc(dirWrite, evdevType, 0x80, ffEffectSize), make([]byte, n))
		})
		if err == nil || errors.Is(err, syscall.ENOTTY) {
			t.Errorf("buffer of %d bytes: err = %v, want a size error before any syscall", n, err)
		}
	}
}

// A file that is not an input device answers ENOTTY; nothing panics and nothing is half-read.
func TestNotADevice(t *testing.T) {
	f, err := os.Open(os.DevNull)
	if err != nil {
		t.Skip(err)
	}
	defer f.Close()
	if _, err := ReadCaps(f); err == nil {
		t.Error("ReadCaps on /dev/null succeeded")
	}
	if _, err := UploadRumble(f, -1, 1, 1, 10); !errors.Is(err, syscall.ENOTTY) {
		t.Errorf("UploadRumble err = %v, want ENOTTY", err)
	}
	if err := EraseEffect(f, 0); !errors.Is(err, syscall.ENOTTY) {
		t.Errorf("EraseEffect err = %v, want ENOTTY", err)
	}
}

func TestRumbleEffectLayout(t *testing.T) {
	b := RumbleEffect(-1, 0x7fff, 0x4000, 400)
	if len(b) != ffEffectSize {
		t.Fatalf("len = %d", len(b))
	}
	le := binary.LittleEndian
	if le.Uint16(b[0:]) != ffRumble || int16(le.Uint16(b[2:])) != -1 || le.Uint16(b[10:]) != 400 ||
		le.Uint16(b[16:]) != 0x7fff || le.Uint16(b[18:]) != 0x4000 {
		t.Errorf("effect = % x", b)
	}
	p := PlayRecord(3, 1)
	if len(p) != 24 || le.Uint16(p[16:]) != evFF || le.Uint16(p[18:]) != 3 || le.Uint32(p[20:]) != 1 {
		t.Errorf("play record = % x", p)
	}
}

func TestDecodeAbs(t *testing.T) {
	b := make([]byte, absInfoSize)
	for i, v := range []int32{5, -32768, 32767, 16, 128, 0} {
		binary.LittleEndian.PutUint32(b[i*4:], uint32(v))
	}
	got := decodeAbs(1, b)
	want := AbsInfo{Code: 1, Value: 5, Min: -32768, Max: 32767, Fuzz: 16, Flat: 128}
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestBit(t *testing.T) {
	b := []byte{0b0000_0101, 0x80}
	for n, want := range map[int]bool{0: true, 1: false, 2: true, 15: true, 14: false, 16: false, 1000: false} {
		if bit(b, n) != want {
			t.Errorf("bit %d = %v", n, !want)
		}
	}
}
