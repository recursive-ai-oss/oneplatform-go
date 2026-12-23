//go:build linux && !android

package media

// Linux has no system decoder to ask, so compressed sound is decoded in Go:
// MP3, AAC (LC, HE-AAC and HE-AAC v2), FLAC, Opus and Vorbis, from their own
// files (Ogg for Opus and Vorbis, or FLAC) or from MPEG-4, QuickTime, Matroska
// and WebM. No picture codec is decoded.

import (
	"errors"
	"io"
	"os"
	"time"

	"recursiveai.org/go/oneaudio"
	"recursiveai.org/go/onemedia"
)

// failure turns what the Go decoders said into this package's errors.
func failure(err error, codec string) error { return goFailure(err, codec) }

// openRemote copies a URL to a temporary file: the decoders read files.
func openRemote(name string) (*Reader, error) { return fetchRemote(name) }

// openPlatform reads a container with its demultiplexer and anything else as
// an audio stream.
func openPlatform(name string, _ bool, info mp4Info) (*systemMedia, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	m, err := openContainer(f, st.Size(), info)
	if errors.Is(err, onemedia.ErrUnknownContainer) {
		m, err = openStream(f, info)
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	m.close = func() { f.Close() }
	return m, nil
}

// openContainer reads the tracks of an MPEG-4, QuickTime, Matroska or WebM
// file.
func openContainer(f *os.File, size int64, info mp4Info) (*systemMedia, error) {
	r, err := onemedia.Open(f, size)
	if err != nil {
		if errors.Is(err, onemedia.ErrUnknownContainer) {
			return nil, err
		}
		return nil, failure(err, "")
	}
	m := &systemMedia{}
	origin, err := startTime(f, size)
	if err != nil {
		return nil, failure(err, "")
	}
	if d, ok := r.Duration(); ok {
		m.duration = d
		// A file whose times start late states where it ends.
		if d > origin {
			m.duration = d - origin
		}
	}
	for _, t := range r.Tracks() {
		switch {
		case t.Kind == onemedia.KindAudio && m.audio == nil:
			m.audio = &AudioTrack{Codec: t.CodecString, SampleRate: t.Audio.SampleRate, Channels: t.Audio.Channels}
			m.openAudio = func() (audioSource, error) { return openPackets(f, size, t, info.audio.codec, origin) }
		case t.Kind == onemedia.KindVideo && m.video == nil:
			m.video = &VideoTrack{Codec: t.CodecString, Width: t.Video.Width, Height: t.Video.Height, FrameRate: t.Video.FrameRate.Float()}
			m.openVideo = func() (videoSource, error) {
				codec := t.CodecString
				if info.video.codec != "" {
					codec = info.video.codec
				}
				return nil, &CodecError{Codec: codec, Reason: "no video decoder on this system"}
			}
		}
	}
	return m, nil
}

// The bounds of the look for the first time of each track.
const (
	startPackets  = 1 << 12
	startPerTrack = 32
)

// startTime is the time of the first sound or picture of a Matroska or WebM
// file, which a recording of a live stream does not put at zero (RFC 9559
// counts from the start of the stream). MPEG-4 times are already those of the
// presentation.
func startTime(f *os.File, size int64) (time.Duration, error) {
	var magic [4]byte
	if _, err := f.ReadAt(magic[:], 0); err != nil || string(magic[:]) != "\x1a\x45\xdf\xa3" {
		return 0, nil
	}
	r, err := onemedia.Open(f, size)
	if err != nil {
		return 0, err
	}
	wanted := map[int]onemedia.Track{}
	for _, t := range r.Tracks() {
		if (t.Kind == onemedia.KindAudio || t.Kind == onemedia.KindVideo) && t.Err == nil {
			wanted[t.ID] = t
		}
	}
	var p onemedia.Packet
	seen := map[int]int{}
	full := 0
	start, found := time.Duration(0), false
	for range startPackets {
		if full == len(wanted) {
			break
		}
		// Damage is reported when the track itself is read.
		if err := r.ReadPacket(&p); err != nil {
			break
		}
		t, ok := wanted[p.Track]
		if !ok || seen[p.Track] >= startPerTrack {
			continue
		}
		if seen[p.Track]++; seen[p.Track] == startPerTrack {
			full++
		}
		at := t.Timebase.Duration(p.PTS)
		if rate := t.Audio.SampleRate; t.Kind == onemedia.KindAudio && rate > 0 {
			at += framesDuration(int64(p.SkipStart), rate)
		}
		if !found || at < start {
			start, found = at, true
		}
	}
	return max(start, 0), nil
}

// packetSound decodes one audio track of a container.
type packetSound struct {
	r              *onemedia.Reader
	track          onemedia.Track
	dec            oneaudio.Decoder
	codec          string
	packet         onemedia.Packet
	buf            []float32
	rate, channels int
	// origin is the track's time of the file's time zero.
	origin time.Duration
	// end is where the last block ended, while going is set.
	end   time.Duration
	going bool
}

// timeSlack is how far a packet's time may be from the end of the sound before
// it and still continue it: Matroska counts in milliseconds by default.
const timeSlack = 2 * time.Millisecond

func openPackets(f *os.File, size int64, t onemedia.Track, codec string, origin time.Duration) (audioSource, error) {
	if codec == "" {
		codec = t.CodecString
	}
	codecs := map[onemedia.Codec]oneaudio.Codec{onemedia.CodecMP3: oneaudio.MP3, onemedia.CodecAAC: oneaudio.AAC,
		onemedia.CodecFLAC: oneaudio.FLAC, onemedia.CodecOpus: oneaudio.Opus,
		onemedia.CodecVorbis: oneaudio.Vorbis}
	c, known := codecs[t.Codec]
	if !known {
		return nil, &CodecError{Codec: codec, Reason: "there is no decoder for it"}
	}
	if t.Err != nil {
		return nil, &CodecError{Codec: codec, Reason: t.Err.Error()}
	}
	dec, err := oneaudio.NewDecoder(c, t.Config)
	if err != nil {
		return nil, failure(err, codec)
	}
	// The sound has its own reader, so that it moves alone.
	r, err := onemedia.Open(f, size)
	if err != nil {
		return nil, failure(err, codec)
	}
	r.Select(t.ID)
	format := dec.Format()
	return &packetSound{r: r, track: t, dec: dec, codec: codec, rate: format.SampleRate, channels: format.Channels, origin: origin}, nil
}

func (s *packetSound) next() ([]float32, time.Duration, int, int, error) {
	for {
		if err := s.r.ReadPacket(&s.packet); err != nil {
			return nil, 0, s.rate, s.channels, failure(err, s.codec)
		}
		if need := s.dec.MaxFrames() * max(2, s.dec.Format().Channels); len(s.buf) < need {
			s.buf = make([]float32, need)
		}
		n, err := s.dec.Decode(s.packet.Data, s.buf)
		if errors.Is(err, io.ErrShortBuffer) {
			// The packet was not consumed and its format is known now; no
			// packet holds more than MaxFrames of eight channels.
			s.buf = make([]float32, s.dec.MaxFrames()*maxChannels)
			n, err = s.dec.Decode(s.packet.Data, s.buf)
		}
		if err != nil {
			return nil, 0, s.rate, s.channels, failure(err, s.codec)
		}
		format := s.dec.Format()
		s.rate, s.channels = format.SampleRate, format.Channels
		from := min(s.outputFrames(s.packet.SkipStart), n)
		to := n - min(s.outputFrames(s.packet.SkipEnd), n)
		// Packet.Discard is not looked at: what lies before a seek target is cut
		// by time, and a container that states no packet durations (Matroska)
		// marks the packet that holds the target too.
		if from >= to {
			continue
		}
		at := s.track.Timebase.Duration(s.packet.PTS) + framesDuration(int64(from), s.rate) - s.origin
		if s.going && (at-s.end).Abs() < timeSlack {
			at = s.end
		}
		s.end, s.going = at+framesDuration(int64(to-from), s.rate), true
		return s.buf[from*s.channels : to*s.channels], at, s.rate, s.channels, nil
	}
}

// outputFrames turns a number of frames at the rate the container states into
// frames of the decoder. The two differ only for AAC whose configuration does
// not declare spectral band replication (SBR) although the stream carries it:
// the container then counts at the core's rate, half the decoder's.
func (s *packetSound) outputFrames(n int) int {
	if r := s.track.Audio.SampleRate; r > 0 {
		return int(int64(n) * int64(s.rate) / int64(r))
	}
	return n
}

func (s *packetSound) start(t time.Duration) error {
	s.dec.Reset()
	s.going = false
	// What the decoder wants before a target can grow once it has seen the
	// stream, so it is asked at every seek.
	preroll := s.dec.Preroll()
	frames := preroll.Frames
	if r := s.track.Audio.SampleRate; r > 0 && s.rate > 0 {
		frames = int((int64(frames)*int64(r) + int64(s.rate) - 1) / int64(s.rate))
	}
	s.r.SetPreroll(s.track.ID, preroll.Packets, frames)
	return failure(s.r.Seek(t+s.origin), s.codec)
}

func (s *packetSound) close() {}

// systemContainer reports whether a MIME type is read here.
func systemContainer(t string) bool {
	switch t {
	case "video/mp4", "video/x-m4v", "video/quicktime", "audio/mp4", "audio/x-m4a", "audio/mpeg", "audio/mp3",
		"audio/aac", "audio/flac", "audio/x-flac", "audio/ogg", "audio/opus", "application/ogg",
		"audio/webm", "video/webm", "audio/matroska", "video/matroska", "audio/x-matroska", "video/x-matroska":
		return true
	}
	return false
}

// canDecode reports whether there is a Go decoder.
func canDecode(codec string) bool {
	switch codec {
	case "aac", "mp3", "flac", "opus", "vorbis":
		return true
	}
	return false
}
