// Package media decodes the pictures and sound of a media file into pixels and
// float samples. It neither draws, plays nor keeps a clock: the caller decides
// when to read and where the result goes.
//
// The uncompressed containers are read on every system: WAVE (.wav), AIFF and
// AIFF-C (.aif, .aiff, .aifc) and Core Audio Format (.caf), with integer,
// float, A-law or mu-law samples.
//
// Compressed media, in its usual containers, is read by different decoders on
// each system:
//
//   - macOS and Windows use the system's own, AVFoundation and Media
//     Foundation. They bundle no codec, so what plays there is what the system
//     decodes, pictures such as H.264 and H.265 included.
//   - Linux has none to ask, so sound is decoded in Go: MP3, AAC (LC, HE-AAC
//     and HE-AAC v2), FLAC, Opus and Vorbis, alone, in Ogg (FLAC, Opus,
//     Vorbis), in MPEG-4 and QuickTime, or in Matroska and WebM. No pictures
//     are decoded.
//   - On other systems compressed media is an error matching
//     [ErrUnsupported].
package media

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/url"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"
)

var (
	// ErrUnsupported means there is no decoder for the container or codec.
	ErrUnsupported = fmt.Errorf("media: unsupported format: %w", errors.ErrUnsupported)
	// ErrDamaged means the file does not follow its format or cannot be
	// decoded to its end.
	ErrDamaged = errors.New("media: damaged file")
	// ErrClosed is returned by a reader that was closed.
	ErrClosed = errors.New("media: reader closed")
	// ErrInvalidPath is returned by [Open] for an empty name or a URL it does
	// not take.
	ErrInvalidPath = errors.New("media: invalid path")
)

// CodecError says that the system has no decoder for a track or file. It
// matches [ErrUnsupported].
type CodecError struct {
	// Codec names what there is no decoder for, such as "hvc1"; it is empty
	// when the container itself is not understood.
	Codec string
	// Reason is what the system said.
	Reason string
}

// Error names the codec and gives the system's reason.
func (e *CodecError) Error() string {
	if e.Codec == "" {
		return "media: unsupported format: " + e.Reason
	}
	return "media: no decoder for " + e.Codec + ": " + e.Reason
}

// Unwrap returns [ErrUnsupported].
func (e *CodecError) Unwrap() error { return ErrUnsupported }

// Limits on what a header or a decoder may claim.
const (
	maxChannels = 32
	maxRate     = 768000
	maxSide     = 16384
	// blockFrames is how many frames one [Block] of uncompressed sound holds
	// at most.
	blockFrames = 4096
)

// Info describes a file.
type Info struct {
	// Duration is zero when the file does not tell.
	Duration time.Duration
	// Audio is the first sound track, nil if there is none.
	Audio *AudioTrack
	// Video is the first picture track, nil if there is none.
	Video *VideoTrack
}

// AudioTrack describes decoded sound.
type AudioTrack struct {
	// Codec names the encoding in the file, such as "mp4a.40.2", "mp3",
	// "flac", "pcm-s16" or "alaw".
	Codec string
	// SampleRate is in frames per second; Channels samples make one frame.
	SampleRate, Channels int
}

// VideoTrack describes decoded pictures.
type VideoTrack struct {
	// Codec names the encoding in the file, such as "avc1.64001F".
	Codec string
	// Width and Height are the size of the pictures as coded, not turned.
	Width, Height int
	// FrameRate is the average in pictures per second, 0 if unknown.
	FrameRate float64
	// Rotation is how far, clockwise in degrees (0, 90, 180 or 270), a player
	// turns the pictures: the rotation in an MPEG-4 or QuickTime track header.
	// It is 0 for other containers and for http URLs on Windows.
	Rotation int
}

// Block is a run of decoded sound.
type Block struct {
	// Samples holds Channels values per frame, interleaved, nominally -1 to 1.
	Samples []float32
	// Time is when the first frame plays.
	Time time.Duration
}

// Frame is one decoded picture, converted to RGB with the colour matrix and
// range the stream states. A stream that states none is taken as BT.601 below
// 720 lines and BT.709 from 720, limited range.
type Frame struct {
	// Pix holds 4 bytes per pixel in blue, green, red, alpha order, rows top
	// to bottom, Width*4 bytes apart. The pictures are opaque.
	Pix []byte
	// Width and Height are in pixels.
	Width, Height int
	// Time is when the picture is shown and Duration for how long.
	Time, Duration time.Duration
}

type audioStream interface {
	read() (Block, error)
	seek(time.Duration) error
	close()
}

type videoStream interface {
	read(*Frame) error
	seek(time.Duration) error
	close()
}

// Reader reads one file. Sound and pictures are read independently:
// [Reader.ReadAudio] and [Reader.ReadFrame] may run on two goroutines at once.
// Every method is safe for concurrent use. Reads can block, for a long time
// over a network.
type Reader struct {
	info Info

	// amu guards the sound, vmu the pictures; whoever needs both takes amu
	// first.
	amu, vmu         sync.Mutex
	audio            audioStream
	video            videoStream
	audioErr, vidErr error
	release          func() error
	closed           bool
}

// Open reads the file at a path or file: URL, and on macOS, Windows and Linux
// an http or https URL: Media Foundation streams it, while the others read
// files only, so there the whole of it (at most 4 GiB) is first copied to a temporary file. A
// missing file is an error matching [io/fs.ErrNotExist].
func Open(name string) (*Reader, error) {
	switch scheme, _, _ := strings.Cut(name, ":"); strings.ToLower(scheme) {
	case "file":
		u, err := url.Parse(name)
		if err != nil || u.Host != "" && u.Host != "localhost" {
			return nil, ErrInvalidPath
		}
		name = u.Path
		// file:///C:/clip.mp4 has the drive behind a slash.
		if runtime.GOOS == "windows" && len(name) > 2 && name[0] == '/' && name[2] == ':' {
			name = name[1:]
		}
	case "http", "https":
		if !systemDecoders {
			return nil, ErrInvalidPath
		}
		if u, err := url.Parse(name); err != nil || u.Host == "" {
			return nil, ErrInvalidPath
		}
		return openRemote(name)
	}
	if name == "" {
		return nil, ErrInvalidPath
	}
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err == nil && !st.Mode().IsRegular() {
		err = ErrInvalidPath
	}
	var r *Reader
	if err == nil {
		r, err = openPCM(f, st.Size())
	}
	if err == nil {
		r.release = f.Close
		return r, nil
	}
	f.Close()
	if systemDecoders && errors.Is(err, ErrUnsupported) {
		return openSystem(name, false, nil)
	}
	return nil, err
}

// NewReader reads a file of the given size from src. The container is told
// from its first bytes. The system decoders read files only, so for anything
// but uncompressed sound src is first copied to a temporary file, which
// [Reader.Close] removes.
func NewReader(src io.ReaderAt, size int64) (*Reader, error) {
	if size < 0 {
		return nil, fmt.Errorf("%w: size %d", ErrDamaged, size)
	}
	r, err := openPCM(src, size)
	if err == nil || !systemDecoders || !errors.Is(err, ErrUnsupported) {
		return r, err
	}
	return openSpooled(src, size)
}

func openSpooled(src io.ReaderAt, size int64) (*Reader, error) {
	var head [16]byte
	n, err := src.ReadAt(head[:], 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return openCopy(io.NewSectionReader(src, 0, size), size, head[:n])
}

// openCopy reads src, which starts with head, through a temporary file that
// the reader removes when it closes. size is how many bytes src must give, or
// -1.
func openCopy(src io.Reader, size int64, head []byte) (*Reader, error) {
	// The system tells a file's type by its name.
	f, err := os.CreateTemp("", "media-*"+extension(head))
	if err != nil {
		return nil, err
	}
	name := f.Name()
	remove := func() error {
		if err := os.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	copied, err := io.Copy(f, src)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && size >= 0 && copied != size {
		err = fmt.Errorf("%w: %d of %d bytes", ErrDamaged, copied, size)
	}
	var r *Reader
	if err == nil {
		r, err = openSystem(name, false, remove)
	}
	if err != nil {
		remove()
		return nil, err
	}
	return r, nil
}

// extension is the file name ending that goes with a file's first bytes.
func extension(h []byte) string {
	s := string(h)
	switch {
	case len(s) >= 12 && s[4:8] == "ftyp":
		switch s[8:11] {
		case "M4A":
			return ".m4a"
		case "qt ":
			return ".mov"
		}
		return ".mp4"
	case strings.HasPrefix(s, "ID3"):
		return ".mp3"
	case len(s) >= 2 && s[0] == 0xff && s[1]&0xf6 == 0xf0:
		return ".aac"
	case len(s) >= 2 && s[0] == 0xff && s[1]&0xe0 == 0xe0:
		return ".mp3"
	case strings.HasPrefix(s, "fLaC"):
		return ".flac"
	case strings.HasPrefix(s, "RIFF") && len(s) >= 12 && s[8:12] == "AVI ":
		return ".avi"
	case strings.HasPrefix(s, "RIFF"):
		return ".wav"
	case strings.HasPrefix(s, "FORM"):
		return ".aiff"
	case strings.HasPrefix(s, "caff"):
		return ".caf"
	case strings.HasPrefix(s, "OggS"):
		return ".ogg"
	case strings.HasPrefix(s, "\x1a\x45\xdf\xa3"):
		return ".mkv"
	case strings.HasPrefix(s, "\x30\x26\xb2\x75"):
		return ".wmv"
	}
	return ".mp4"
}

// Info describes the file.
func (r *Reader) Info() Info {
	i := r.info
	if i.Audio != nil {
		a := *i.Audio
		i.Audio = &a
	}
	if i.Video != nil {
		v := *i.Video
		i.Video = &v
	}
	return i
}

// ReadAudio returns the next block of sound, or [io.EOF] at the end and for a
// file without sound.
func (r *Reader) ReadAudio() (Block, error) {
	r.amu.Lock()
	defer r.amu.Unlock()
	switch {
	case r.closed:
		return Block{}, ErrClosed
	case r.audioErr != nil:
		return Block{}, r.audioErr
	case r.audio == nil:
		return Block{}, io.EOF
	}
	return r.audio.read()
}

// ReadFrame decodes the next picture into f, reusing f.Pix when it is large
// enough, so a caller that keeps a picture passes a fresh Frame for the next.
// It returns [io.EOF] at the end and for a file without pictures.
func (r *Reader) ReadFrame(f *Frame) error {
	r.vmu.Lock()
	defer r.vmu.Unlock()
	switch {
	case r.closed:
		return ErrClosed
	case r.vidErr != nil:
		return r.vidErr
	case r.video == nil:
		return io.EOF
	}
	return r.video.read(f)
}

// Seek makes the next picture the one shown at t and the next block of sound
// start at t, clamped to the file.
func (r *Reader) Seek(t time.Duration) error {
	r.amu.Lock()
	defer r.amu.Unlock()
	r.vmu.Lock()
	defer r.vmu.Unlock()
	if r.closed {
		return ErrClosed
	}
	t = max(t, 0)
	if r.info.Duration > 0 {
		t = min(t, r.info.Duration)
	}
	if r.audio != nil {
		if err := r.audio.seek(t); err != nil {
			return err
		}
	}
	if r.video != nil {
		return r.video.seek(t)
	}
	return nil
}

// Close releases the decoders and the file. It waits for reads in progress.
func (r *Reader) Close() error {
	r.amu.Lock()
	defer r.amu.Unlock()
	r.vmu.Lock()
	defer r.vmu.Unlock()
	if r.closed {
		return nil
	}
	r.closed = true
	if r.audio != nil {
		r.audio.close()
	}
	if r.video != nil {
		r.video.close()
	}
	if r.release != nil {
		return r.release()
	}
	return nil
}

// Support is how likely a MIME type plays, as HTML's canPlayType answers.
type Support uint8

// The answers: no, maybe (the container is known) and probably (the codecs
// named can be decoded).
const (
	No Support = iota
	Maybe
	Probably
)

// String returns "no", "maybe" or "probably".
func (s Support) String() string {
	switch s {
	case Maybe:
		return "maybe"
	case Probably:
		return "probably"
	}
	return "no"
}

// CanPlayType reports whether a MIME type, which may name codecs, plays here:
// a known container with none named is [Maybe], with only codecs that can be
// decoded [Probably], and an unknown container or codec [No]. The uncompressed
// containers answer on every system, the others where the system's decoders
// are used.
func CanPlayType(mimeType string) Support {
	if len(mimeType) > 1024 {
		return No
	}
	t, params, err := mime.ParseMediaType(mimeType)
	if err != nil {
		return No
	}
	sound := false
	switch t {
	case "audio/wav", "audio/wave", "audio/x-wav", "audio/vnd.wave", "audio/aiff", "audio/x-aiff", "audio/x-caf":
		sound = true
	default:
		if !systemDecoders || !systemContainer(t) {
			return No
		}
	}
	codecs, named := params["codecs"]
	if !named {
		return Maybe
	}
	n := 0
	for c := range strings.SplitSeq(codecs, ",") {
		if n++; n > 16 {
			return No
		}
		c = strings.TrimSpace(c)
		if sound {
			// The WAVE format tags of the codecs read here (RFC 2361).
			if c != "1" && c != "3" && c != "6" && c != "7" {
				return No
			}
		} else if f := codecFamily(c); f == "" || !canDecode(f) {
			return No
		}
	}
	return Probably
}

// codecFamily names the decoder an RFC 6381 codec string needs.
func codecFamily(c string) string {
	head, rest, _ := strings.Cut(strings.ToLower(c), ".")
	switch head {
	case "avc1", "avc3":
		return "h264"
	case "hvc1":
		return "h265"
	case "hev1":
		return "hev1"
	case "av01":
		return "av1"
	case "vp09", "vp9":
		return "vp9"
	case "vp08", "vp8":
		return "vp8"
	case "mp4a":
		switch object, _, _ := strings.Cut(rest, "."); object {
		case "40", "66", "67", "68":
			return "aac"
		case "69", "6b":
			return "mp3"
		}
		return ""
	case "mp3", "flac", "alac", "opus", "vorbis", "ac-3", "ec-3":
		return head
	}
	return ""
}
