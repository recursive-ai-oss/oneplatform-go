package media_test

import (
	"bytes"
	"math"
	"os"
	"testing"
	"time"

	"recursiveai.org/go/oneplatform/media"
)

// lag is by how many frames the interleaved stereo sound is behind its
// source: the shift, of up to 1100 frames either way (two tones of 440 and
// 1000 Hz repeat together every 2205), under which the two agree best over the n frames of the sound from frame from. at gives the two
// channels of the source at a frame.
func lag(s []float32, from, n int, at func(int) (float64, float64)) int {
	best, found := math.Inf(-1), 0
	for l := -1100; l <= 1100; l++ {
		var product, a, b float64
		for i := from; i < from+n; i++ {
			if i+l < 0 || 2*(i+l)+1 >= len(s) {
				continue
			}
			left, right := at(i)
			x, y := float64(s[2*(i+l)]), float64(s[2*(i+l)+1])
			product += x*left + y*right
			a += x*x + y*y
			b += left*left + right*right
		}
		if c := product / math.Sqrt(a*b); c > best {
			best, found = c, l
		}
	}
	return found
}

// checkTrim reads a file whose source is known: it must hold exactly frames
// frames, begin with the source's first sample, late by late frames, and do
// the same after a seek.
func checkTrim(t *testing.T, r *media.Reader, rate, frames, late int, seek time.Duration, at func(int) (float64, float64)) {
	t.Helper()
	if a := r.Info().Audio; a == nil || a.SampleRate != rate || a.Channels != 2 {
		t.Fatalf("%+v %+v", r.Info(), r.Info().Audio)
	}
	s, first := sound(t, r)
	if first != 0 || len(s) != 2*frames {
		t.Error("from", first, "frames", len(s)/2, "want", frames)
	}
	// The very start, and a stretch further in.
	for _, from := range []int{0, frames / 2} {
		if l := lag(s, from, rate/20, at); l != late {
			t.Error("from frame", from, "late by", l, "want", late)
		}
	}
	if err := r.Seek(seek); err != nil {
		t.Fatal(err)
	}
	after, then := sound(t, r)
	skipped := int(seek.Seconds() * float64(rate))
	if (then-seek).Abs() > time.Millisecond || len(after) != 2*(frames-skipped) {
		t.Error("seek to", then, len(after)/2, "want", frames-skipped)
	}
	shifted := func(i int) (float64, float64) { return at(i + skipped) }
	if l := lag(after, 0, rate/20, shifted); l != late {
		t.Error("after the seek late by", l, "want", late)
	}
}

// A sine sweeping upwards, as in sweep.m4a and sweep-opus.mp4.
func sweep(rate int) func(int) (float64, float64) {
	return func(i int) (float64, float64) {
		x := float64(i) / float64(rate)
		if x < 0 || x >= 0.5 {
			return 0, 0
		}
		v := math.Sin(2 * math.Pi * (200*x + 1800*x*x))
		return v, v
	}
}

func TestTrimAACEditList(t *testing.T) {
	checkTrim(t, open(t, "sweep.m4a"), 44100, 22050, 0, 250*time.Millisecond, sweep(44100))
}

func TestTrimOpusInMP4(t *testing.T) {
	checkTrim(t, open(t, "sweep-opus.mp4"), 48000, 24000, 0, 250*time.Millisecond, sweep(48000))
}

// The he clips are six seconds of 440 Hz on the left and 1000 Hz on the right.
func heSource(i int) (float64, float64) {
	x := float64(i) / 44100
	if x < 0 || x >= 6 {
		return 0, 0
	}
	return math.Sin(2 * math.Pi * 440 * x), math.Sin(2 * math.Pi * 1000 * x)
}

// The configuration declares SBR: the container counts at the output rate and
// includes the delay of SBR.
func TestTrimHEAAC(t *testing.T) {
	for _, name := range []string{"he.m4a", "he2.m4a"} {
		t.Run(name, func(t *testing.T) {
			checkTrim(t, open(t, name), 44100, 6*44100, 0, 3*time.Second, heSource)
		})
	}
}

// The same streams under a configuration that says nothing of SBR: the
// container counts at the core's rate, so its trims are doubled, and the 962
// frames that SBR delays the sound by are not among them.
func TestTrimUndeclaredSBR(t *testing.T) {
	for name, config := range map[string][2]string{
		"he.m4a":  {"\x13\x90\x56\xe5\xa0", "\x13\x90\x00\x00\x00"},
		"he2.m4a": {"\x13\x88\x56\xe5\xa5\x48\x80", "\x13\x88\x00\x00\x00\x00\x00"},
	} {
		t.Run(name, func(t *testing.T) {
			b, err := os.ReadFile("testdata/" + name)
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Count(b, []byte(config[0])) != 1 {
				t.Fatal("the AudioSpecificConfig is not where it was")
			}
			b = bytes.Replace(b, []byte(config[0]), []byte(config[1]), 1)
			r, err := media.NewReader(bytes.NewReader(b), int64(len(b)))
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			checkTrim(t, r, 44100, 6*44100, 962, 3*time.Second, heSource)
		})
	}
}
