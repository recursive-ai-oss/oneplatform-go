//go:build windows || (linux && !android)

package media

// Compressed sound decoded in Go: all of it on Linux, and MP3 files on
// Windows.

import (
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"recursiveai.org/go/oneaudio"
	"recursiveai.org/go/onemedia"
)

// goFailure turns what the Go decoders said into this package's errors.
func goFailure(err error, codec string) error {
	switch {
	case err == nil || errors.Is(err, io.EOF):
		return err
	case errors.Is(err, errors.ErrUnsupported):
		return &CodecError{Codec: codec, Reason: err.Error()}
	case errors.Is(err, oneaudio.ErrFormat), errors.Is(err, oneaudio.ErrLimit),
		errors.Is(err, onemedia.ErrFormat), errors.Is(err, onemedia.ErrLimit),
		errors.Is(err, io.ErrUnexpectedEOF):
		return fmt.Errorf("%w: %w", ErrDamaged, err)
	}
	return err
}

// openStream reads a file that is one audio stream: MP3, FLAC, AAC in ADTS, or
// Ogg with Opus, Vorbis or FLAC.
func openStream(f *os.File, _ mp4Info) (*systemMedia, error) {
	s, err := oneaudio.Open(f)
	if err != nil {
		return nil, goFailure(err, "")
	}
	format := s.Format()
	codec := format.Codec.String()
	if format.Codec == oneaudio.AAC {
		codec = "mp4a.40.2"
	}
	m := &systemMedia{audio: &AudioTrack{Codec: codec, SampleRate: format.SampleRate, Channels: format.Channels}}
	if frames, _ := s.Len(); frames >= 0 && format.SampleRate > 0 {
		m.duration = framesDuration(frames, format.SampleRate)
	}
	m.openAudio = func() (audioSource, error) {
		return &streamSound{s: s, codec: codec, format: format}, nil
	}
	return m, nil
}

type streamSound struct {
	s      *oneaudio.Stream
	codec  string
	format oneaudio.Format
	buf    []float32
}

func (s *streamSound) next() ([]float32, time.Duration, int, int, error) {
	rate, channels := s.format.SampleRate, s.format.Channels
	if s.buf == nil {
		s.buf = make([]float32, blockFrames*channels)
	}
	pos := s.s.Position()
	n, err := s.s.Read(s.buf)
	if n == 0 && err == nil {
		err = io.ErrNoProgress
	}
	if err != nil {
		return nil, 0, rate, channels, goFailure(err, s.codec)
	}
	at := framesDuration(pos, rate)
	return s.buf[:n*channels], at, rate, channels, nil
}

func (s *streamSound) start(t time.Duration) error {
	if err := s.s.SeekFrame(durationFrames(t, s.format.SampleRate)); err != nil {
		return goFailure(err, s.codec)
	}
	return nil
}

func (s *streamSound) close() { s.s.Close() }
