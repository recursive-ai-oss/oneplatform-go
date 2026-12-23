//go:build (darwin && !ios && (amd64 || arm64)) || windows || (linux && !android)

package media_test

import (
	"bytes"
	"os"
	"testing"
	"time"

	"recursiveai.org/go/oneplatform/media"
)

// A player learns where a file ends from Info: both ways of opening tell it.
func TestDuration(t *testing.T) {
	for _, name := range []string{"tone.mp3", "tone.flac", "tone.m4a", "tone.aac"} {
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
			// Half a second, give or take the encoder's padding.
			for _, r := range []*media.Reader{open(t, name), memory} {
				if d := r.Info().Duration; d < 450*time.Millisecond || d > 600*time.Millisecond {
					t.Error(d)
				}
			}
		})
	}
}
