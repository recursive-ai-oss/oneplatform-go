//go:build (darwin && !ios && (amd64 || arm64)) || windows || (linux && !android)

package media

import (
	"os"
	"time"
)

const systemDecoders = true

// openSystem reads a file or URL with the system's decoders. release runs when
// the reader closes.
func openSystem(name string, isURL bool, release func() error) (*Reader, error) {
	file := mp4Info{video: mp4Track{depth: 8}}
	if !isURL {
		if f, err := os.Open(name); err == nil {
			if st, err := f.Stat(); err == nil {
				file = readMP4(f, st.Size())
			}
			f.Close()
		}
	}
	m, err := openPlatform(name, isURL, file)
	if err != nil {
		return nil, err
	}
	return assemble(m, file, release)
}

// systemMedia is what a system's demuxer found in a file.
type systemMedia struct {
	duration time.Duration
	// audio and video are nil when the file has no such track; open starts
	// the decoder.
	audio     *AudioTrack
	video     *VideoTrack
	openAudio func() (audioSource, error)
	openVideo func() (videoSource, error)
	// most cuts the sound at this many frames, 0 for no limit.
	most int64
	// shiftToZero takes a track's first sample as time zero.
	shiftToZero bool
	close       func()
}

// assemble makes a reader of the tracks, using what the file's own boxes say
// over what the system says.
func assemble(m *systemMedia, file mp4Info, release func() error) (*Reader, error) {
	r := &Reader{info: Info{Duration: m.duration, Audio: m.audio, Video: m.video}}
	if a := m.audio; a != nil {
		if file.audio.codec != "" {
			a.Codec = file.audio.codec
		}
		src, err := m.openAudio()
		if err == nil {
			var s *audioDecode
			if s, err = newAudio(src, m.duration, m.shiftToZero); err == nil {
				s.most = m.most
				a.SampleRate, a.Channels, r.audio = s.rate, s.channels, s
			} else {
				src.close()
			}
		}
		r.audioErr = err
	}
	if v := m.video; v != nil {
		if file.video.codec != "" {
			v.Codec = file.video.codec
		}
		if file.video.frameRate > 0 {
			v.FrameRate = file.video.frameRate
		}
		v.Rotation = file.video.rotation
		src, err := m.openVideo()
		if err == nil {
			var s *videoDecode
			if s, err = newVideo(src, m.duration, v.FrameRate, m.shiftToZero); err == nil {
				r.video = s
			} else {
				src.close()
			}
		}
		r.vidErr = err
	}
	r.release = func() error {
		m.close()
		if release != nil {
			return release()
		}
		return nil
	}
	if r.audio != nil || r.video != nil {
		return r, nil
	}
	err := r.vidErr
	if err == nil {
		err = r.audioErr
	}
	if err == nil {
		err = &CodecError{Reason: "the system finds no sound or pictures in the file"}
	}
	// The caller keeps release when there is no reader.
	m.close()
	return nil, err
}
