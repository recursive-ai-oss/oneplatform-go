package media

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strings"
	"time"

	"recursiveai.org/go/oneaudio"
	"recursiveai.org/go/oneplatform/internal/ffi/windows"
)

// Media Foundation counts time in units of 100 nanoseconds.
const tick = 100 * time.Nanosecond

// maxTicks keeps a time from overflowing a Duration.
const maxTicks = int64(math.MaxInt64 / tick)

func ticks(v int64) time.Duration { return time.Duration(min(max(v, -maxTicks), maxTicks)) * tick }

// openRemote hands a URL to Media Foundation, which streams it.
func openRemote(name string) (*Reader, error) { return openSystem(name, true, nil) }

// failure turns what Media Foundation said into this package's errors.
func failure(err error, codec string) error {
	var h windows.HRESULT
	if !errors.As(err, &h) {
		return err
	}
	switch uint32(h) {
	// MF_E_UNSUPPORTED_BYTESTREAM_TYPE, MF_E_INVALIDMEDIATYPE,
	// MF_E_TOPO_CODEC_NOT_FOUND and MF_E_UNSUPPORTED_FORMAT (mferror.h).
	case 0xc00d36c4, 0xc00d36b4, 0xc00d5212, 0xc00d3e98:
		return &CodecError{Codec: codec, Reason: "Media Foundation has no decoder for it: " + h.Error()}
	}
	return fmt.Errorf("%w: Media Foundation: %w", ErrDamaged, h)
}

// codecName is the name of a subtype: a FourCC, or a WAVE format tag.
func codecName(sub windows.GUID) string {
	switch sub.Data1 {
	case 0x1610:
		return "mp4a.40.2"
	case 0x55:
		return "mp3"
	case 0xf1ac:
		return "flac"
	case 0x6c61:
		return "alac"
	case 0x704f:
		return "opus"
	}
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], sub.Data1)
	for _, c := range b {
		if c < ' ' || c > '~' {
			return fmt.Sprintf("0x%x", sub.Data1)
		}
	}
	switch s := strings.TrimRight(string(b[:]), " "); s {
	case "H264":
		return "avc1"
	case "HEVC", "H265", "HVC1":
		return "hvc1"
	case "VP90":
		return "vp09"
	case "AV01":
		return "av01"
	default:
		return s
	}
}

func pair(v uint64) (int, int) { return int(v >> 32), int(uint32(v)) }

func openPlatform(name string, isURL bool, file mp4Info) (*systemMedia, error) {
	if !isURL {
		if m := openMP3(name); m != nil {
			return m, nil
		}
	}
	if err := windows.StartMedia(); err != nil {
		return nil, &CodecError{Reason: "Media Foundation is not available: " + err.Error()}
	}
	probe, err := windows.OpenSourceReader(name, false)
	if err != nil {
		return nil, failure(err, "")
	}
	defer probe.Release()
	m := &systemMedia{duration: ticks(probe.Duration()), shiftToZero: true, close: func() {}}
	// Media Foundation states no length for some bare streams, FLAC among
	// them; the stream itself does.
	if m.duration <= 0 && !isURL {
		m.duration = streamLength(name)
	}
	if t, err := probe.NativeType(windows.MFAudioStream); err == nil {
		defer t.Release()
		sub, _ := t.GUID(windows.MFMTSubtype)
		rate, _ := t.Uint32(windows.MFMTAudioRate)
		channels, _ := t.Uint32(windows.MFMTAudioChannels)
		m.audio = &AudioTrack{Codec: codecName(sub), SampleRate: int(min(rate, maxRate)), Channels: int(min(channels, maxChannels))}
		codec := m.audio.Codec
		if file.audio.codec != "" {
			codec = file.audio.codec
		}
		m.openAudio = func() (audioSource, error) { return openSound(name, codec) }
	}
	if t, err := probe.NativeType(windows.MFVideoStream); err == nil {
		defer t.Release()
		sub, _ := t.GUID(windows.MFMTSubtype)
		size, _ := t.Uint64(windows.MFMTFrameSize)
		w, h := pair(size)
		if w > maxSide || h > maxSide {
			w, h = 0, 0
		}
		m.video = &VideoTrack{Codec: codecName(sub), Width: w, Height: h}
		if rate, ok := t.Uint64(windows.MFMTFrameRate); ok {
			if n, d := pair(rate); d > 0 {
				m.video.FrameRate = float64(n) / float64(d)
			}
		}
		codec := m.video.Codec
		if file.video.codec != "" {
			codec = file.video.codec
		}
		stated := colorOf(t)
		track := m.video
		m.openVideo = func() (videoSource, error) {
			return openPictures(name, codec, file.video.depth > 8, stated, track)
		}
	}
	return m, nil
}

// openMP3 reads an MP3 file with the Go decoder, nil for any other file.
// Media Foundation hands out the encoder's delay and padding, which a LAME
// header says to take off, as sound.
func openMP3(name string) *systemMedia {
	f, err := os.Open(name)
	if err != nil {
		return nil
	}
	m, err := openStream(f, mp4Info{})
	if err != nil || m.audio.Codec != oneaudio.MP3.String() {
		f.Close()
		return nil
	}
	m.close = func() { f.Close() }
	return m
}

type mfSound struct {
	reader         windows.SourceReader
	name, codec    string
	rate, channels int
	samples        []float32
}

// streamLength is how long a file that is one audio stream says it lasts, or 0.
func streamLength(name string) time.Duration {
	f, err := os.Open(name)
	if err != nil {
		return 0
	}
	defer f.Close()
	s, err := oneaudio.Open(f)
	if err != nil {
		return 0
	}
	defer s.Close()
	frames, _ := s.Len()
	if rate := s.Format().SampleRate; frames > 0 && rate > 0 {
		return framesDuration(frames, rate)
	}
	return 0
}

func openSound(name, codec string) (audioSource, error) {
	s := &mfSound{name: name, codec: codec}
	if err := s.open(); err != nil {
		return nil, s.fail(err)
	}
	return s, nil
}

func (s *mfSound) open() error {
	reader, err := windows.OpenSourceReader(s.name, false)
	if err != nil {
		return err
	}
	s.reader = reader
	if err = reader.Select(windows.MFAudioStream); err == nil {
		// The reader inserts the decoder, and a resampler if it needs one.
		err = reader.SetType(windows.MFAudioStream, windows.MFMediaTypeAudio, windows.MFAudioFormatFloat)
	}
	if err == nil {
		err = s.format()
	}
	if err != nil {
		s.reader.Release()
	}
	return err
}

func (s *mfSound) format() error {
	t, err := s.reader.CurrentType(windows.MFAudioStream)
	if err != nil {
		return err
	}
	defer t.Release()
	rate, _ := t.Uint32(windows.MFMTAudioRate)
	channels, _ := t.Uint32(windows.MFMTAudioChannels)
	s.rate, s.channels = int(min(rate, maxRate+1)), int(min(channels, maxChannels+1))
	return nil
}

// maxEmpty bounds the reads in a row that give no sample.
const maxEmpty = 1 << 16

// read returns the next sample of a stream; changed is called when the type
// it comes in changes.
func read(reader windows.SourceReader, stream uint32, changed func() error) (windows.MFSample, time.Duration, error) {
	for range maxEmpty {
		sample, flags, at, err := reader.Read(stream)
		if err == nil && flags&windows.MFReaderError != 0 {
			err = errors.New("the source reader stopped")
			err = fmt.Errorf("%w: %w", ErrDamaged, err)
		}
		if err == nil && flags&windows.MFReaderTypeChanged != 0 {
			err = changed()
		}
		if err != nil {
			sample.Release()
			return windows.MFSample{}, 0, err
		}
		if sample.Valid() {
			return sample, ticks(at), nil
		}
		if flags&windows.MFReaderEndOfStream != 0 {
			return sample, 0, io.EOF
		}
	}
	return windows.MFSample{}, 0, fmt.Errorf("%w: the stream gives no samples", ErrDamaged)
}

func (s *mfSound) next() ([]float32, time.Duration, int, int, error) {
	sample, at, err := read(s.reader, windows.MFAudioStream, s.format)
	if err != nil {
		return nil, 0, s.rate, s.channels, s.fail(err)
	}
	defer sample.Release()
	b, err := sample.Lock(0)
	if err != nil {
		return nil, 0, s.rate, s.channels, s.fail(err)
	}
	defer b.Unlock()
	s.samples = s.samples[:0]
	for i := 0; i+4 <= len(b.Data); i += 4 {
		s.samples = append(s.samples, math.Float32frombits(binary.LittleEndian.Uint32(b.Data[i:])))
	}
	return s.samples, at, s.rate, s.channels, nil
}

func (s *mfSound) fail(err error) error {
	if err == nil || errors.Is(err, io.EOF) {
		return err
	}
	return failure(err, s.codec)
}

// start seeks a new reader: the FLAC source refuses to move once it has read,
// and a reader it refused never returns from its next read. That source also
// lands past the time asked for, so FLAC is decoded from the start instead
// and the samples before t are dropped.
func (s *mfSound) start(t time.Duration) error {
	s.reader.Release()
	err := s.open()
	if err == nil && s.codec != "flac" {
		if err = s.reader.SeekTo(int64(t / tick)); err != nil {
			s.reader.Release()
		}
	}
	return s.fail(err)
}
func (s *mfSound) close() { s.reader.Release() }

// color is the matrix and range a media type states, if it does.
type color struct {
	matrix, nominalRange uint32
}

func colorOf(t windows.MFAttributes) color {
	var c color
	c.matrix, _ = t.Uint32(windows.MFMTYUVMatrix)
	c.nominalRange, _ = t.Uint32(windows.MFMTNominalRange)
	return c
}

type mfPictures struct {
	reader    windows.SourceReader
	codec     string
	deep, rgb bool
	// stated is what the file's own type says of colour.
	stated color
	// The layout of the decoded pictures: size is the whole buffer, the rest
	// the part that shows.
	sizeW, sizeH, stride     int
	left, top, width, height int
	full                     bool
	matrix                   colorMatrix
	// track is told the size of the pictures while the reader opens.
	track  *VideoTrack
	sample windows.MFSample
}

func openPictures(name, codec string, deep bool, stated color, track *VideoTrack) (videoSource, error) {
	open := func(convert bool, sub windows.GUID) (windows.SourceReader, error) {
		reader, err := windows.OpenSourceReader(name, convert)
		if err != nil {
			return reader, err
		}
		err = reader.Select(windows.MFVideoStream)
		if err == nil {
			err = reader.SetType(windows.MFVideoStream, windows.MFMediaTypeVideo, sub)
		}
		if err != nil {
			reader.Release()
		}
		return reader, err
	}
	s := &mfPictures{codec: codec, deep: deep, stated: stated, track: track}
	sub := windows.MFVideoFormatNV12
	if deep {
		sub = windows.MFVideoFormatP010
	}
	reader, err := open(false, sub)
	if err != nil {
		// A stream the reader cannot hand over as 4:2:0: the system converts
		// it to RGB.
		s.rgb, s.deep = true, false
		if reader, err = open(true, windows.MFVideoFormatRGB32); err != nil {
			return nil, &CodecError{Codec: codec, Reason: "Media Foundation has no decoder for it: " + err.Error()}
		}
	}
	s.reader = reader
	if err := s.format(); err != nil {
		reader.Release()
		return nil, failure(err, codec)
	}
	return s, nil
}

func (s *mfPictures) format() error {
	t, err := s.reader.CurrentType(windows.MFVideoStream)
	if err != nil {
		return err
	}
	defer t.Release()
	size, _ := t.Uint64(windows.MFMTFrameSize)
	w, h := pair(size)
	if w <= 0 || h <= 0 || w > maxSide || h > maxSide {
		return fmt.Errorf("%w: a picture of %d by %d", ErrDamaged, w, h)
	}
	s.sizeW, s.sizeH = w, h
	s.left, s.top, s.width, s.height = 0, 0, w, h
	// MFVideoArea: the offsets as 16.16 fixed point, then the size.
	var area [16]byte
	if n, ok := t.Blob(windows.MFMTAperture, area[:]); ok && n == len(area) {
		left := int(int16(binary.LittleEndian.Uint16(area[2:])))
		top := int(int16(binary.LittleEndian.Uint16(area[6:])))
		cx, cy := int(int32(binary.LittleEndian.Uint32(area[8:]))), int(int32(binary.LittleEndian.Uint32(area[12:])))
		if left >= 0 && top >= 0 && cx > 0 && cy > 0 && left+cx <= w && top+cy <= h {
			s.left, s.top, s.width, s.height = left, top, cx, cy
		}
	}
	s.stride = 0
	if v, ok := t.Uint32(windows.MFMTDefaultStride); ok {
		s.stride = int(int32(v))
	}
	c := colorOf(t)
	if c.matrix == 0 {
		c.matrix = s.stated.matrix
	}
	if c.nominalRange == 0 {
		c.nominalRange = s.stated.nominalRange
	}
	s.full = c.nominalRange == 1 // MFNominalRange_0_255
	// MFVideoTransferMatrix.
	switch c.matrix {
	case 1:
		s.matrix = bt709
	case 2:
		s.matrix = bt601
	case 3:
		s.matrix = st240m
	case 4, 5:
		s.matrix = bt2020
	default:
		s.matrix = defaultMatrix(s.height)
	}
	if s.track != nil {
		s.track.Width, s.track.Height = s.width, s.height
	}
	return nil
}

func (s *mfPictures) next() (time.Duration, time.Duration, error) {
	s.sample.Release()
	sample, at, err := read(s.reader, windows.MFVideoStream, s.format)
	// Info is read without a lock once the reader is open.
	s.track = nil
	if errors.Is(err, io.EOF) {
		return 0, 0, err
	}
	if err != nil {
		return 0, 0, failure(err, s.codec)
	}
	s.sample = sample
	return at, ticks(sample.Duration()), nil
}

func (s *mfPictures) convert(f *Frame) error {
	if !s.sample.Valid() {
		return fmt.Errorf("%w: no picture", ErrDamaged)
	}
	rows := s.sizeH + (s.sizeH+1)/2
	if s.rgb {
		rows = s.sizeH
	}
	b, err := s.sample.Lock(rows)
	if err != nil {
		return failure(err, s.codec)
	}
	defer b.Unlock()
	perPixel := 1
	switch {
	case s.rgb:
		perPixel = 4
	case s.deep:
		perPixel = 2
	}
	pitch, flipped := b.Pitch, false
	if pitch == 0 {
		// A contiguous buffer: rows of the type's stride, negative for an
		// image stored bottom up.
		pitch, flipped = s.stride, s.stride < 0
		if flipped {
			pitch = -pitch
		}
		if pitch == 0 {
			pitch = s.sizeW * perPixel
		}
	}
	if pitch < s.sizeW*perPixel || pitch > maxSide*8 || len(b.Data) < pitch*rows {
		return fmt.Errorf("%w: a picture's memory is too small", ErrDamaged)
	}
	if !s.rgb {
		return (&picture{y: b.Data, uv: b.Data[pitch*s.sizeH:], yStride: pitch, uvStride: pitch,
			width: s.width, height: s.height, left: s.left, top: s.top, deep: s.deep, full: s.full, matrix: s.matrix}).convert(f)
	}
	f.resize(s.width, s.height)
	for row := range s.height {
		y := s.top + row
		if flipped {
			y = s.sizeH - 1 - y
		}
		dst := f.Pix[row*s.width*4 : (row+1)*s.width*4]
		copy(dst, b.Data[y*pitch+s.left*4:])
		for i := 3; i < len(dst); i += 4 {
			dst[i] = 255
		}
	}
	return nil
}

func (s *mfPictures) start(t time.Duration) error {
	s.sample.Release()
	if err := s.reader.SeekTo(int64(t / tick)); err != nil {
		return failure(err, s.codec)
	}
	return nil
}

func (s *mfPictures) close() {
	s.sample.Release()
	s.reader.Release()
}

// systemContainer reports whether Media Foundation reads a MIME type.
func systemContainer(t string) bool {
	switch t {
	case "video/mp4", "video/x-m4v", "video/quicktime", "audio/mp4", "audio/x-m4a", "audio/mpeg", "audio/mp3",
		"audio/aac", "audio/flac", "audio/x-flac", "video/x-msvideo", "video/x-ms-wmv", "audio/x-ms-wma",
		"video/webm", "audio/webm", "video/x-matroska":
		return true
	}
	return false
}

// canDecode asks Media Foundation for a decoder.
func canDecode(codec string) bool {
	fourCC := func(s string) uint32 { return binary.LittleEndian.Uint32([]byte(s)) }
	switch codec {
	case "h264":
		return windows.HasDecoder(true, fourCC("H264"))
	case "h265", "hev1":
		return windows.HasDecoder(true, fourCC("HEVC"))
	case "vp8":
		return windows.HasDecoder(true, fourCC("VP80"))
	case "vp9":
		return windows.HasDecoder(true, fourCC("VP90"))
	case "av1":
		return windows.HasDecoder(true, fourCC("AV01"))
	case "aac":
		return windows.HasDecoder(false, 0x1610)
	case "mp3":
		return windows.HasDecoder(false, 0x55)
	case "flac":
		return windows.HasDecoder(false, 0xf1ac)
	case "alac":
		return windows.HasDecoder(false, 0x6c61)
	case "opus":
		return windows.HasDecoder(false, 0x704f)
	}
	return false
}
