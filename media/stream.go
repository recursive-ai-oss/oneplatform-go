package media

import (
	"errors"
	"fmt"
	"io"
	"time"
)

// audioSource is one track's sound as a system decoder hands it out.
type audioSource interface {
	// next returns the next samples, interleaved, which stay good until the
	// next call, the time of the first and their format. The format is set
	// with io.EOF too when it is known.
	next() (samples []float32, at time.Duration, rate, channels int, err error)
	// start makes next go on from t or a little before.
	start(t time.Duration) error
	close()
}

// videoSource is one track's pictures as a system decoder hands them out.
type videoSource interface {
	// next decodes a picture and returns when it shows and for how long, 0 if
	// unknown.
	next() (at, duration time.Duration, err error)
	// convert writes the picture of the last next into f.
	convert(f *Frame) error
	// start makes next go on from the picture shown at t or one before it.
	start(t time.Duration) error
	close()
}

// nearStart is how late a track's first sample may be and still be taken as
// time zero, where the system does not apply a file's edit list.
const nearStart = 500 * time.Millisecond

type audioDecode struct {
	src            audioSource
	rate, channels int
	length         time.Duration
	// origin is the source's time of the file's time zero, from where the
	// reader was sought to.
	origin, from time.Duration
	// most is how many frames the file says it holds, 0 when it does not.
	most int64
	// held is the block read at open to learn the format.
	held   *Block
	ended  bool
	failed error
}

// newAudio reads the first block, which tells the format the decoder settled
// on.
func newAudio(src audioSource, length time.Duration, shiftToZero bool) (*audioDecode, error) {
	s := &audioDecode{src: src, length: length}
	samples, at, rate, channels, err := src.next()
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if channels < 1 || channels > maxChannels || rate < 1 || rate > maxRate {
		return nil, fmt.Errorf("%w: %d channels at %d frames per second", ErrDamaged, channels, rate)
	}
	s.rate, s.channels = rate, channels
	if err != nil {
		s.ended = true
		return s, nil
	}
	if shiftToZero && at >= -nearStart && at <= nearStart {
		s.origin = at
	}
	s.held = &Block{Samples: append([]float32(nil), samples...), Time: at}
	return s, nil
}

// maxBlank bounds the blocks in a row without a whole frame.
const maxBlank = 1 << 12

func (s *audioDecode) read() (Block, error) {
	blank := 0
	for {
		var b Block
		switch {
		case s.failed != nil:
			return Block{}, s.failed
		case s.held != nil:
			b, s.held = *s.held, nil
		case s.ended:
			return Block{}, io.EOF
		default:
			samples, at, rate, channels, err := s.src.next()
			if errors.Is(err, io.EOF) {
				s.ended = true
				continue
			}
			if err == nil && (rate != s.rate || channels != s.channels) {
				err = fmt.Errorf("%w: the sound changes its format", ErrDamaged)
			}
			if err != nil {
				s.failed = err
				continue
			}
			b = Block{Samples: append([]float32(nil), samples...), Time: at}
		}
		b.Time -= s.origin
		frames := int64(len(b.Samples) / s.channels)
		if frames > 0 {
			blank = 0
		} else if blank++; blank > maxBlank {
			s.failed = fmt.Errorf("%w: the decoder gives empty blocks", ErrDamaged)
			continue
		}
		if b.Time < s.from {
			// Rounded to the nearest frame: times are in coarser units.
			skip := durationFrames(min(s.from-b.Time, time.Hour)+time.Second/time.Duration(2*s.rate), s.rate)
			if skip >= frames {
				continue
			}
			b.Samples = b.Samples[skip*int64(s.channels):]
			b.Time += framesDuration(skip, s.rate)
			frames -= skip
		}
		if s.most > 0 {
			// What a decoder gives past the stated end is its own padding.
			left := s.most - durationFrames(b.Time+time.Second/time.Duration(2*s.rate), s.rate)
			if left <= 0 {
				s.ended = true
				continue
			}
			frames = min(frames, left)
		}
		if frames > 0 {
			b.Samples = b.Samples[:frames*int64(s.channels)]
			return b, nil
		}
	}
}

func (s *audioDecode) seek(t time.Duration) error {
	s.held, s.failed, s.from = nil, nil, t
	s.ended = s.length > 0 && t >= s.length
	if s.ended {
		return nil
	}
	s.failed = s.src.start(t + s.origin)
	return s.failed
}

func (s *audioDecode) close() { s.src.close() }

type videoDecode struct {
	src    videoSource
	length time.Duration
	// frame is how long a picture lasts when the decoder does not say.
	frame        time.Duration
	origin, from time.Duration
	// held is set while the source has a picture that was not handed out, the
	// one decoded at open.
	held            bool
	heldAt, heldFor time.Duration
	ended           bool
	failed          error
}

// newVideo decodes the first picture, so that a codec the system lacks shows
// now.
func newVideo(src videoSource, length time.Duration, frameRate float64, shiftToZero bool) (*videoDecode, error) {
	s := &videoDecode{src: src, length: length}
	if frameRate > 0 {
		s.frame = time.Duration(float64(time.Second) / frameRate)
	}
	at, d, err := src.next()
	switch {
	case errors.Is(err, io.EOF):
		s.ended = true
	case err != nil:
		return nil, err
	default:
		s.held, s.heldAt, s.heldFor = true, at, d
		if shiftToZero && at >= -nearStart && at <= nearStart {
			s.origin = at
		}
	}
	return s, nil
}

func (s *videoDecode) read(f *Frame) error {
	for {
		var at, d time.Duration
		switch {
		case s.failed != nil:
			return s.failed
		case s.held:
			at, d, s.held = s.heldAt, s.heldFor, false
		case s.ended:
			return io.EOF
		default:
			var err error
			at, d, err = s.src.next()
			if errors.Is(err, io.EOF) {
				s.ended = true
				continue
			}
			if err != nil {
				s.failed = err
				continue
			}
		}
		at -= s.origin
		if d <= 0 {
			d = s.frame
		}
		// The picture shown at from is the last one that has not ended by
		// then; a millisecond covers the rounding of times.
		if s.from > 0 && at < s.from && at+d <= s.from+time.Millisecond {
			continue
		}
		if err := s.src.convert(f); err != nil {
			return err
		}
		f.Time, f.Duration = at, d
		return nil
	}
}

func (s *videoDecode) seek(t time.Duration) error {
	s.held, s.failed, s.from = false, nil, t
	s.ended = s.length > 0 && t >= s.length
	if s.ended {
		return nil
	}
	s.failed = s.src.start(t + s.origin)
	return s.failed
}

func (s *videoDecode) close() { s.src.close() }
