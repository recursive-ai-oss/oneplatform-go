// Package pulse is a client of the PulseAudio native protocol, as far as
// playing sound needs it.
//
// The protocol has no published specification. The message layouts here are
// those seen on the socket between stock clients (paplay, pactl, and programs
// using the public libpulse API) and a private server; testdata/README.md says
// which exchange shows each.
package pulse

import (
	"encoding/binary"
	"errors"
)

// ErrMalformed means the server sent something that does not follow the
// protocol.
var ErrMalformed = errors.New("pulse: malformed message")

// A control message is a run of values, each led by a byte naming its type.
const (
	tagString     = 't'
	tagNullString = 'N'
	tagU32        = 'L'
	tagU8         = 'B'
	tagSampleSpec = 'a'
	tagArbitrary  = 'x'
	tagTrue       = '1'
	tagFalse      = '0'
	tagTimeval    = 'T'
	tagUsec       = 'U'
	tagS64        = 'r'
	tagU64        = 'R'
	tagChannelMap = 'm'
	tagCVolume    = 'v'
	tagPropList   = 'P'
)

// writer builds a control message.
type writer []byte

func (w *writer) u32(v uint32) { *w = binary.BigEndian.AppendUint32(append(*w, tagU32), v) }
func (w *writer) u8(v byte)    { *w = append(*w, tagU8, v) }
func (w *writer) null()        { *w = append(*w, tagNullString) }

// str writes s, which ends at its first NUL if it has one.
func (w *writer) str(s string) {
	*w = append(*w, tagString)
	for i := range len(s) {
		if s[i] == 0 {
			break
		}
		*w = append(*w, s[i])
	}
	*w = append(*w, 0)
}

func (w *writer) boolean(b bool) {
	if b {
		*w = append(*w, tagTrue)
	} else {
		*w = append(*w, tagFalse)
	}
}

func (w *writer) arbitrary(b []byte) {
	*w = append(binary.BigEndian.AppendUint32(append(*w, tagArbitrary), uint32(len(b))), b...)
}

// props writes key, value pairs; each value is a NUL-terminated string.
func (w *writer) props(kv ...string) {
	*w = append(*w, tagPropList)
	for i := 0; i+1 < len(kv); i += 2 {
		w.str(kv[i])
		v := append([]byte(kv[i+1]), 0)
		w.u32(uint32(len(v)))
		w.arbitrary(v)
	}
	w.null()
}

func (w *writer) sampleSpec(format byte, channels, rate int) {
	*w = binary.BigEndian.AppendUint32(append(*w, tagSampleSpec, format, byte(channels)), uint32(rate))
}

func (w *writer) channelMap(positions []byte) {
	*w = append(append(*w, tagChannelMap, byte(len(positions))), positions...)
}

func (w *writer) cvolume(channels int, v uint32) {
	*w = append(*w, tagCVolume, byte(channels))
	for range channels {
		*w = binary.BigEndian.AppendUint32(*w, v)
	}
}

func (w *writer) timeval(sec, usec uint32) {
	*w = binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(append(*w, tagTimeval), sec), usec)
}

// reader takes values off a control message. The first value that is not what
// was asked for sets err, and every later one is zero.
type reader struct {
	b   []byte
	err error
}

// take returns the next n bytes after the type byte tag.
func (r *reader) take(tag byte, n int) []byte {
	if r.err != nil {
		return nil
	}
	if len(r.b) < 1+n || r.b[0] != tag {
		r.err = ErrMalformed
		return nil
	}
	v := r.b[1 : 1+n]
	r.b = r.b[1+n:]
	return v
}

func (r *reader) u32() uint32 {
	if v := r.take(tagU32, 4); v != nil {
		return binary.BigEndian.Uint32(v)
	}
	return 0
}

func (r *reader) usec() uint64 {
	if v := r.take(tagUsec, 8); v != nil {
		return binary.BigEndian.Uint64(v)
	}
	return 0
}

func (r *reader) s64() int64 {
	if v := r.take(tagS64, 8); v != nil {
		return int64(binary.BigEndian.Uint64(v))
	}
	return 0
}

func (r *reader) boolean() bool {
	if r.err != nil {
		return false
	}
	if len(r.b) == 0 || r.b[0] != tagTrue && r.b[0] != tagFalse {
		r.err = ErrMalformed
		return false
	}
	v := r.b[0] == tagTrue
	r.b = r.b[1:]
	return v
}

func (r *reader) timeval() { r.take(tagTimeval, 8) }
