package media

import (
	"bytes"
	"math"
	"os"
	"testing"
)

func parse(b []byte) mp4Info { return readMP4(bytes.NewReader(b), int64(len(b))) }

func TestMP4(t *testing.T) {
	for name, want := range map[string]mp4Info{
		"colors.mp4":  {video: mp4Track{codec: "avc1.64000A", frameRate: 10, depth: 8}},
		"rotated.mp4": {video: mp4Track{codec: "avc1.64000A", frameRate: 10, depth: 8, rotation: 90}},
		"deep.mp4":    {video: mp4Track{codec: "hvc1", frameRate: 10, depth: 10}},
		"tone.m4a":    {audio: mp4Track{codec: "mp4a.40.2"}, video: mp4Track{depth: 8}},
	} {
		b, err := os.ReadFile("testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		got := parse(b)
		if math.Abs(got.video.frameRate-want.video.frameRate) < 0.01 {
			got.video.frameRate = want.video.frameRate
		}
		if got != want {
			t.Errorf("%s: %+v, want %+v", name, got, want)
		}
		// Cut off anywhere, it gives what it can.
		for n := range b {
			parse(b[:n])
		}
	}
}

func FuzzMP4(f *testing.F) {
	for _, name := range []string{"rotated.mp4", "tone.m4a", "deep.mp4"} {
		b, err := os.ReadFile("testdata/" + name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		parse(b)
		gaplessFrames(bytes.NewReader(b))
	})
}

func TestGaplessLength(t *testing.T) {
	b, err := os.ReadFile("testdata/tone.mp3")
	if err != nil {
		t.Fatal(err)
	}
	if n := gaplessFrames(bytes.NewReader(b)); n != 22050 {
		t.Error(n)
	}
	for n := range min(len(b), 400) {
		gaplessFrames(bytes.NewReader(b[:n]))
	}
}
