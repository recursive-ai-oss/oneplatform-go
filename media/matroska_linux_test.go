package media_test

import (
	"math"
	"testing"
	"time"
)

// Each file holds half a second of 440 Hz, in the containers and codecs that
// Linux reads beyond MPEG-4 and bare MPEG streams. frames allows for what a
// container cannot state: the encoder's padding, and in Matroska a start
// rounded to a millisecond.
func TestOggAndMatroska(t *testing.T) {
	for _, c := range []struct {
		name, codec  string
		rate, frames int
		slack        int
		rms          float64
		duration     time.Duration
	}{
		{"tone.ogg", "vorbis", 44100, 22050, 0, 0.125, 500 * time.Millisecond},
		{"tone.oga", "flac", 44100, 22050, 0, 0.125, 500 * time.Millisecond},
		{"vorbis.mka", "vorbis", 44100, 21922, 0, 0.125, 500 * time.Millisecond},
		{"opus.webm", "opus", 48000, 24000, 0, 0.125, 508 * time.Millisecond},
		// A live recording: no stated length, its first block at 100 s.
		{"live.webm", "opus", 48000, 24000, 400, 0.125, 0},
		{"flac.mka", "flac", 44100, 22050, 0, 0.25, 500 * time.Millisecond},
		{"aac.mkv", "mp4a.40.2", 44100, 22050, 1600, 0.25, 523 * time.Millisecond},
		{"mp3.mka", "mp4a.6b", 44100, 22050, 1200, 0.24, 548 * time.Millisecond},
		// Beside H.264 with B pictures, all times 100 s late.
		{"bframes.mkv", "vorbis", 44100, 21922, 0, 0.125, 500 * time.Millisecond},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := open(t, c.name)
			info := r.Info()
			if a := info.Audio; a == nil || a.Codec != c.codec || a.SampleRate != c.rate || a.Channels != 2 {
				t.Fatalf("%+v %+v", info, info.Audio)
			}
			if (info.Duration - c.duration).Abs() > 2*time.Millisecond {
				t.Error("duration", info.Duration)
			}
			s, first := sound(t, r)
			frames := len(s) / 2
			if frames < c.frames || frames > c.frames+c.slack || first < 0 || first > 5*time.Millisecond {
				t.Error("frames", frames, "from", first)
			}
			rms, hz := measure(s, 0, c.rate, c.rate/20, c.rate*9/20)
			if math.Abs(rms-c.rms) > 0.02 || math.Abs(hz-440) > 5 {
				t.Error("rms", rms, "hz", hz)
			}
			if err := r.Seek(250 * time.Millisecond); err != nil {
				t.Fatal(err)
			}
			after, at := sound(t, r)
			want := frames - int((250*time.Millisecond-first).Seconds()*float64(c.rate))
			if (at-250*time.Millisecond).Abs() > time.Millisecond || abs(len(after)/2-want) > c.rate/1000+1 {
				t.Error("seek to", at, len(after)/2, "want", want)
			}
		})
	}
}

func abs(n int) int { return max(n, -n) }
