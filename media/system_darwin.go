//go:build darwin && !ios && (amd64 || arm64)

package media

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"recursiveai.org/go/oneplatform/internal/ffi/darwin"
)

// openRemote copies a URL to a temporary file: AVAssetReader reads files only.
func openRemote(name string) (*Reader, error) { return fetchRemote(name) }

// failure turns what AVFoundation said into this package's errors.
func failure(err error, codec string) error {
	if err == nil || errors.Is(err, io.EOF) {
		return err
	}
	var e *darwin.MediaError
	if !errors.As(err, &e) {
		return err
	}
	switch e.Code {
	// AVErrorFileFormatNotRecognized, AVErrorDecoderNotFound,
	// AVErrorDecoderTemporarilyUnavailable, AVErrorOperationNotSupportedForAsset
	// (AVError.h) and kVTCouldNotFindVideoDecoderErr (VTErrors.h).
	case -11828, -11833, -11834, -11838, -12906:
		return &CodecError{Codec: codec, Reason: e.Reason}
	}
	return fmt.Errorf("%w: %s (%d)", ErrDamaged, e.Reason, e.Code)
}

func fourCC(v uint32) string {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], v)
	return strings.TrimRight(string(b[:]), " \x00")
}

// codecName is the name of a CoreMedia media subtype.
func codecName(v uint32) string {
	switch s := fourCC(v); s {
	case "aac":
		return "mp4a.40.2"
	case ".mp3":
		return "mp3"
	case "fLaC":
		return "flac"
	default:
		return s
	}
}

func openPlatform(name string, _ bool, file mp4Info) (*systemMedia, error) {
	f, err := darwin.OpenMedia(name)
	if err != nil {
		var e *darwin.MediaError
		if errors.As(err, &e) && e.Code == 0 {
			return nil, &CodecError{Reason: e.Reason}
		}
		return nil, failure(err, "")
	}
	m := &systemMedia{duration: f.Duration, close: f.Close}
	// AVFoundation takes the encoder's delay off the start of an MP3, but now
	// and then leaves as much again of silence at the end.
	if t := f.Audio; t != nil && codecName(t.FourCC) == "mp3" {
		if src, err := os.Open(name); err == nil {
			m.most = gaplessFrames(src)
			src.Close()
		}
	}
	if t := f.Audio; t != nil {
		m.audio = &AudioTrack{Codec: codecName(t.FourCC), SampleRate: int(t.SampleRate), Channels: t.Channels}
		codec := m.audio.Codec
		if file.audio.codec != "" {
			codec = file.audio.codec
		}
		m.openAudio = func() (audioSource, error) {
			if !t.Decodable {
				return nil, &CodecError{Codec: codec, Reason: "AVFoundation cannot decode the track"}
			}
			o, err := f.AudioOutput()
			if err != nil {
				return nil, failure(err, codec)
			}
			return &avSound{o, codec}, nil
		}
	}
	if t := f.Video; t != nil {
		m.video = &VideoTrack{Codec: codecName(t.FourCC), Width: t.Width, Height: t.Height, FrameRate: t.FrameRate}
		codec := m.video.Codec
		if file.video.codec != "" {
			codec = file.video.codec
		}
		matrix := defaultMatrix(t.Height)
		switch t.Matrix {
		case "ITU_R_709_2":
			matrix = bt709
		case "ITU_R_601_4":
			matrix = bt601
		case "SMPTE_240M_1995":
			matrix = st240m
		case "ITU_R_2020":
			matrix = bt2020
		}
		deep := file.video.depth > 8
		m.openVideo = func() (videoSource, error) {
			if !t.Decodable {
				return nil, &CodecError{Codec: codec, Reason: "AVFoundation cannot decode the track"}
			}
			o, err := f.VideoOutput(deep)
			if err != nil {
				return nil, failure(err, codec)
			}
			return &avPictures{o: o, codec: codec, matrix: matrix, deep: deep, full: t.FullRange}, nil
		}
	}
	return m, nil
}

type avSound struct {
	o     *darwin.MediaOutput
	codec string
}

func (s *avSound) next() ([]float32, time.Duration, int, int, error) {
	samples, at, rate, channels, err := s.o.NextSound()
	return samples, at, int(rate), channels, failure(err, s.codec)
}

func (s *avSound) start(t time.Duration) error { return failure(s.o.Start(t), s.codec) }
func (s *avSound) close()                      { s.o.Close() }

type avPictures struct {
	o          *darwin.MediaOutput
	codec      string
	matrix     colorMatrix
	deep, full bool
}

func (s *avPictures) next() (time.Duration, time.Duration, error) {
	at, d, err := s.o.NextPicture()
	return at, d, failure(err, s.codec)
}

func (s *avPictures) convert(f *Frame) error {
	p, err := s.o.Picture()
	if err != nil {
		return failure(err, s.codec)
	}
	return (&picture{y: p.Y, uv: p.UV, yStride: p.YStride, uvStride: p.UVStride, width: p.Width, height: p.Height,
		deep: s.deep, full: s.full, matrix: s.matrix}).convert(f)
}

// start begins a second early: AVAssetReader gives the picture that is shown
// at its start the start's time, not its own.
func (s *avPictures) start(t time.Duration) error {
	return failure(s.o.Start(max(t-time.Second, 0)), s.codec)
}
func (s *avPictures) close() { s.o.Close() }

// systemContainer reports whether AVFoundation reads a MIME type.
func systemContainer(t string) bool {
	switch t {
	case "video/mp4", "video/x-m4v", "video/quicktime", "audio/mp4", "audio/x-m4a", "audio/mpeg", "audio/mp3",
		"audio/aac", "audio/flac", "audio/x-flac":
		return true
	}
	return false
}

// canDecode reports whether macOS ships a decoder.
func canDecode(codec string) bool {
	switch codec {
	case "h264", "h265", "aac", "mp3", "flac", "alac", "ac-3", "ec-3":
		return true
	case "av1":
		return darwin.HardwareDecodes(0x61763031) // 'av01'
	}
	return false
}
