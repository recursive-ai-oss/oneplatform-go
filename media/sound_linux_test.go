package media_test

import (
	"bytes"
	"errors"
	"io"
	"math"
	"os"
	"testing"
	"time"

	"recursiveai.org/go/oneplatform/media"
)

// measure is the level and the pitch of channel c over frames [from, to).
func measure(s []float32, c, rate, from, to int) (rms, hz float64) {
	sum, crossings := 0.0, 0
	for i := from; i < to; i++ {
		sum += float64(s[2*i+c]) * float64(s[2*i+c])
		if s[2*(i-1)+c] < 0 && s[2*i+c] >= 0 {
			crossings++
		}
	}
	return math.Sqrt(sum / float64(to-from)), float64(crossings) * float64(rate) / float64(to-from)
}

// The he clips are six seconds of 440 Hz on the left and 1000 Hz on the right;
// he2 carries the second channel as parametric stereo.
func TestHEAAC(t *testing.T) {
	for _, name := range []string{"he.m4a", "he2.m4a", "he.aac", "he2.aac"} {
		t.Run(name, func(t *testing.T) {
			r := open(t, name)
			info := r.Info()
			if a := info.Audio; a == nil || a.SampleRate != 44100 || a.Channels != 2 {
				t.Fatalf("%+v %+v", info, info.Audio)
			}
			s, first := sound(t, r)
			frames := len(s) / 2
			rms0, hz0 := measure(s, 0, 44100, 44100, 4*44100)
			rms1, hz1 := measure(s, 1, 44100, 44100, 4*44100)
			if math.Abs(info.Duration.Seconds()-6) > 0.2 || first != 0 || frames < 6*44100 || frames > 6*44100+6000 {
				t.Error("length", info.Duration, frames, first)
			}
			if math.Abs(rms0-0.345) > 0.03 || math.Abs(hz0-440) > 3 || math.Abs(rms1-0.345) > 0.03 || math.Abs(hz1-1000) > 5 {
				t.Error("tones", rms0, hz0, rms1, hz1)
			}
			if err := r.Seek(3 * time.Second); err != nil {
				t.Fatal(err)
			}
			after, at := sound(t, r)
			if (at-3*time.Second).Abs() > time.Millisecond || len(after) != len(s)-2*3*44100 {
				t.Fatal("seek", at, len(after)/2)
			}
			// After a quarter of a second the sound is that of a linear read;
			// parametric stereo in a bare stream needs that long to agree.
			for i := 11025 * 2; i < len(after); i++ {
				if math.Abs(float64(after[i]-s[2*3*44100+i])) > 0.001 {
					t.Fatal("seek differs at frame", i/2)
				}
			}
		})
	}
}

func TestOpus(t *testing.T) {
	for _, name := range []string{"tone.opus", "tone-opus.mp4"} {
		t.Run(name, func(t *testing.T) {
			b, err := os.ReadFile("testdata/" + name)
			if err != nil {
				t.Fatal(err)
			}
			memory, err := media.NewReader(bytes.NewReader(b), int64(len(b)))
			if err != nil {
				t.Fatal(err)
			}
			defer memory.Close()
			for _, r := range []*media.Reader{open(t, name), memory} {
				info := r.Info()
				if a := info.Audio; a == nil || a.Codec != "opus" || a.SampleRate != 48000 || a.Channels != 2 {
					t.Fatalf("%+v %+v", info, info.Audio)
				}
				s, first := sound(t, r)
				rms, hz := measure(s, 1, 48000, 2000, 22000)
				if info.Duration != 500*time.Millisecond || len(s) != 2*24000 || first != 0 || math.Abs(rms-0.125) > 0.02 || math.Abs(hz-440) > 5 {
					t.Error(info.Duration, len(s)/2, first, rms, hz)
				}
				if err := r.Seek(250 * time.Millisecond); err != nil {
					t.Fatal(err)
				}
				after, at := sound(t, r)
				if at != 250*time.Millisecond || len(after) != 2*12000 {
					t.Error("seek", at, len(after)/2)
				}
			}
		})
	}
}

// A second stream with another channel count ends the sound with an error.
func TestChainedOpus(t *testing.T) {
	r := open(t, "chained.opus")
	frames := 0
	for {
		b, err := r.ReadAudio()
		if err == nil {
			frames += len(b.Samples) / 2
			continue
		}
		var codec *media.CodecError
		if errors.Is(err, io.EOF) || !errors.Is(err, errors.ErrUnsupported) || !errors.As(err, &codec) || codec.Codec != "opus" {
			t.Fatal(frames, err)
		}
		if frames != 24000 {
			t.Error(frames)
		}
		return
	}
}

func TestCanPlayTypeOgg(t *testing.T) {
	for in, want := range map[string]media.Support{
		"audio/ogg": media.Maybe, "audio/ogg; codecs=opus": media.Probably,
		"audio/mp4; codecs=\"mp4a.40.5\"": media.Probably, "audio/ogg; codecs=vorbis": media.Probably,
		"video/webm; codecs=\"vp9, opus\"": media.No, "audio/webm; codecs=opus": media.Probably,
		"video/x-matroska": media.Maybe,
	} {
		if got := media.CanPlayType(in); got != want {
			t.Error(in, got)
		}
	}
}
