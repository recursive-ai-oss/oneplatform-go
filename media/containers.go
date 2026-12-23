package media

import (
	"encoding/binary"
	"fmt"
	"math"
)

// maxChunks bounds the walk over a file's chunks.
const maxChunks = 1024

func (r *pcm) header(off int64, n int) ([]byte, error) {
	b := make([]byte, n)
	if got, err := r.src.ReadAt(b, off); got < n {
		return nil, fmt.Errorf("%w: short header: %v", ErrDamaged, err)
	}
	return b, nil
}

// encoding is how one sample is stored.
type encoding struct {
	float, little, unsigned bool
	law                     byte // 'a', 'u' or 0
	bits                    int
}

// finish checks what the header claimed and prepares the decoder. length is the
// bytes of samples at r.data.
func (r *pcm) finish(e encoding, rate float64, channels int, length int64) error {
	if channels < 1 || channels > maxChannels || !(rate >= 1 && rate <= maxRate) {
		return fmt.Errorf("%w: %d channels at %g frames per second", ErrDamaged, channels, rate)
	}
	var one func([]byte) float32
	var order binary.ByteOrder = binary.BigEndian
	if e.little {
		order = binary.LittleEndian
	}
	name := ""
	switch {
	case e.law != 0 && e.bits == 8:
		name = map[byte]string{'a': "alaw", 'u': "mulaw"}[e.law]
		one = func(b []byte) float32 { return float32(g711(b[0], e.law)) / 32768 }
	case e.float && e.bits == 32:
		name = "pcm-f32"
		one = func(b []byte) float32 { return math.Float32frombits(order.Uint32(b)) }
	case e.float && e.bits == 64:
		name = "pcm-f64"
		one = func(b []byte) float32 { return float32(math.Float64frombits(order.Uint64(b))) }
	case !e.float && e.law == 0 && e.bits == 8:
		name = "pcm-s8"
		one = func(b []byte) float32 { return float32(int8(b[0])) / 128 }
		if e.unsigned {
			name = "pcm-u8"
			one = func(b []byte) float32 { return float32(int(b[0])-128) / 128 }
		}
	case !e.float && e.law == 0 && e.bits == 16:
		name = "pcm-s16"
		one = func(b []byte) float32 { return float32(int16(order.Uint16(b))) / 32768 }
	case !e.float && e.law == 0 && e.bits == 24:
		name = "pcm-s24"
		one = func(b []byte) float32 {
			v := uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8
			if e.little {
				v = uint32(b[2])<<24 | uint32(b[1])<<16 | uint32(b[0])<<8
			}
			return float32(int32(v)) / (1 << 31)
		}
	case !e.float && e.law == 0 && e.bits == 32:
		name = "pcm-s32"
		one = func(b []byte) float32 { return float32(int32(order.Uint32(b))) / (1 << 31) }
	default:
		return fmt.Errorf("%w: %d-bit samples", ErrUnsupported, e.bits)
	}
	width := e.bits / 8
	r.size = int64(width * channels)
	r.frames = max(length, 0) / r.size
	r.decode = func(dst []float32, src []byte) {
		for i := range dst {
			dst[i] = one(src[i*width:])
		}
	}
	r.info = AudioTrack{SampleRate: int(rate), Channels: channels, Codec: name}
	r.duration = r.timeOf(r.frames)
	return nil
}

// g711 expands an A-law or mu-law byte to 16 bits (ITU-T G.711).
func g711(b byte, law byte) int16 {
	if law == 'u' {
		b = ^b
		v := (int(b&0x0f)<<3 + 0x84) << (b >> 4 & 7)
		if b&0x80 != 0 {
			return int16(0x84 - v)
		}
		return int16(v - 0x84)
	}
	b ^= 0x55
	v := int(b&0x0f)<<4 + 8
	if seg := int(b >> 4 & 7); seg > 0 {
		v = (v + 0x100) << (seg - 1)
	}
	if b&0x80 == 0 {
		return int16(-v)
	}
	return int16(v)
}

// wave reads a RIFF WAVE file ("Multimedia Programming Interface and Data
// Specifications 1.0", and WAVE_FORMAT_EXTENSIBLE).
func (r *pcm) wave(size int64) error {
	var e encoding
	var rate float64
	var channels int
	have := false
	off := int64(12)
	for range maxChunks {
		h, err := r.header(off, 8)
		if err != nil {
			return err
		}
		n := int64(binary.LittleEndian.Uint32(h[4:]))
		off += 8
		switch string(h[:4]) {
		case "fmt ":
			if n < 16 || n > 4096 {
				return fmt.Errorf("%w: format chunk of %d bytes", ErrDamaged, n)
			}
			f, err := r.header(off, int(n))
			if err != nil {
				return err
			}
			tag := binary.LittleEndian.Uint16(f)
			if tag == 0xfffe && n >= 40 {
				tag = binary.LittleEndian.Uint16(f[24:])
			}
			channels = int(binary.LittleEndian.Uint16(f[2:]))
			rate = float64(binary.LittleEndian.Uint32(f[4:]))
			e = encoding{little: true, bits: int(binary.LittleEndian.Uint16(f[14:]))}
			e.unsigned = e.bits == 8
			switch tag {
			case 1:
			case 3:
				e.float = true
			case 6:
				e.law, e.unsigned = 'a', false
			case 7:
				e.law, e.unsigned = 'u', false
			default:
				return fmt.Errorf("%w: WAVE format tag %#x", ErrUnsupported, tag)
			}
			have = true
		case "data":
			if !have {
				return fmt.Errorf("%w: samples before their format", ErrDamaged)
			}
			r.data = off
			return r.finish(e, rate, channels, min(n, size-off))
		}
		off += n + n&1
	}
	return fmt.Errorf("%w: no samples", ErrDamaged)
}

// extended reads an 80-bit IEEE extended number, AIFF's sample rate.
func extended(b []byte) float64 {
	exp := int(binary.BigEndian.Uint16(b)&0x7fff) - 16383 - 63
	v := math.Ldexp(float64(binary.BigEndian.Uint64(b[2:])), exp)
	if b[0]&0x80 != 0 {
		return -v
	}
	return v
}

// aiff reads Apple's Audio Interchange File Format and AIFF-C.
func (r *pcm) aiff(size int64, compressed bool) error {
	var e encoding
	var rate float64
	var channels int
	var frames, data, length int64
	off := int64(12)
	for range maxChunks {
		if off+8 > size {
			break
		}
		h, err := r.header(off, 8)
		if err != nil {
			return err
		}
		n := int64(binary.BigEndian.Uint32(h[4:]))
		off += 8
		switch string(h[:4]) {
		case "COMM":
			need := 18
			if compressed {
				need = 22
			}
			c, err := r.header(off, need)
			if err != nil {
				return err
			}
			channels = int(binary.BigEndian.Uint16(c))
			frames = int64(binary.BigEndian.Uint32(c[2:]))
			bits := int(binary.BigEndian.Uint16(c[6:]))
			rate = extended(c[8:])
			e = encoding{bits: (bits + 7) / 8 * 8}
			if compressed {
				switch kind := string(c[18:]); kind {
				case "NONE", "twos":
				case "sowt":
					e.little = true
				case "fl32", "FL32":
					e.float, e.bits = true, 32
				case "fl64", "FL64":
					e.float, e.bits = true, 64
				case "alaw", "ALAW":
					e.law, e.bits = 'a', 8
				case "ulaw", "ULAW":
					e.law, e.bits = 'u', 8
				default:
					return fmt.Errorf("%w: AIFF-C compression %q", ErrUnsupported, kind)
				}
			}
		case "SSND":
			s, err := r.header(off, 8)
			if err != nil {
				return err
			}
			skip := int64(binary.BigEndian.Uint32(s))
			data = off + 8 + skip
			length = min(n-8-skip, size-data)
		}
		off += n + n&1
	}
	if data == 0 || channels == 0 {
		return fmt.Errorf("%w: no format or no samples", ErrDamaged)
	}
	r.data = data
	if err := r.finish(e, rate, channels, length); err != nil {
		return err
	}
	r.frames = min(r.frames, frames)
	r.duration = r.timeOf(r.frames)
	return nil
}

// caf reads Apple's Core Audio Format.
func (r *pcm) caf(size int64) error {
	var e encoding
	var rate float64
	var channels int
	have := false
	off := int64(8)
	for range maxChunks {
		h, err := r.header(off, 12)
		if err != nil {
			return err
		}
		n := int64(binary.BigEndian.Uint64(h[4:]))
		off += 12
		switch string(h[:4]) {
		case "desc":
			d, err := r.header(off, 32)
			if err != nil {
				return err
			}
			rate = math.Float64frombits(binary.BigEndian.Uint64(d))
			flags := binary.BigEndian.Uint32(d[12:])
			channels = int(binary.BigEndian.Uint32(d[24:]))
			e = encoding{bits: int(min(binary.BigEndian.Uint32(d[28:]), 1024))}
			switch id := string(d[8:12]); id {
			case "lpcm":
				e.float, e.little = flags&1 != 0, flags&2 != 0
			case "alaw":
				e.law = 'a'
			case "ulaw":
				e.law = 'u'
			default:
				return fmt.Errorf("%w: CAF format %q", ErrUnsupported, id)
			}
			have = true
		case "data":
			if !have {
				return fmt.Errorf("%w: samples before their format", ErrDamaged)
			}
			// A four-byte edit count leads; a size of -1 runs to the end.
			r.data = off + 4
			length := size - r.data
			if n >= 4 {
				length = min(length, n-4)
			}
			return r.finish(e, rate, channels, length)
		}
		if n < 0 || n > size-off {
			break
		}
		off += n
	}
	return fmt.Errorf("%w: no samples", ErrDamaged)
}
