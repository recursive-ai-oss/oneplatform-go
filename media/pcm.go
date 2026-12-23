package media

import (
	"errors"
	"fmt"
	"io"
	"time"
)

// pcm reads uncompressed sound.
type pcm struct {
	info     AudioTrack
	duration time.Duration
	src      io.ReaderAt
	// data is where the samples start; frames and size are how many there are
	// and the bytes of one.
	data, frames, size, pos int64
	decode                  func(dst []float32, src []byte)
	buf                     []byte
}

// openPCM reads the header of a WAVE, AIFF or CAF file; anything else is an
// error matching ErrUnsupported.
func openPCM(src io.ReaderAt, size int64) (*Reader, error) {
	var h [12]byte
	if _, err := src.ReadAt(h[:], 0); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("%w: %d bytes", ErrDamaged, size)
		}
		return nil, err
	}
	r := &pcm{src: src}
	var err error
	switch {
	case string(h[:4]) == "RIFF" && string(h[8:]) == "WAVE":
		err = r.wave(size)
	case string(h[:4]) == "FORM" && (string(h[8:]) == "AIFF" || string(h[8:]) == "AIFC"):
		err = r.aiff(size, string(h[8:]) == "AIFC")
	case string(h[:4]) == "caff":
		err = r.caf(size)
	default:
		err = ErrUnsupported
	}
	if err != nil {
		return nil, err
	}
	track := r.info
	return &Reader{info: Info{Duration: r.duration, Audio: &track}, audio: r}, nil
}

func (r *pcm) read() (Block, error) {
	n := min(r.frames-r.pos, blockFrames)
	if n <= 0 {
		return Block{}, io.EOF
	}
	if r.buf == nil {
		r.buf = make([]byte, blockFrames*r.size)
	}
	b := r.buf[:n*r.size]
	if got, err := r.src.ReadAt(b, r.data+r.pos*r.size); got < len(b) {
		if err == nil || errors.Is(err, io.EOF) {
			err = fmt.Errorf("%w: the samples are cut short", ErrDamaged)
		}
		return Block{}, err
	}
	block := Block{Samples: make([]float32, int(n)*r.info.Channels), Time: r.timeOf(r.pos)}
	r.decode(block.Samples, b)
	r.pos += n
	return block, nil
}

func (r *pcm) timeOf(frame int64) time.Duration {
	return framesDuration(frame, r.info.SampleRate)
}

// framesDuration is how long n frames of sound at rate take.
func framesDuration(n int64, rate int) time.Duration {
	r := int64(rate)
	return time.Duration(n/r)*time.Second + time.Duration(n%r)*time.Second/time.Duration(r)
}

// durationFrames is how many whole frames of sound fit in t.
func durationFrames(t time.Duration, rate int) int64 {
	r := int64(rate)
	return int64(t/time.Second)*r + int64(t%time.Second)*r/int64(time.Second)
}

func (r *pcm) seek(t time.Duration) error {
	switch {
	case t <= 0:
		r.pos = 0
	case t >= r.duration:
		r.pos = r.frames
	default:
		r.pos = min(r.frames, durationFrames(t, r.info.SampleRate))
	}
	return nil
}

func (r *pcm) close() {}
