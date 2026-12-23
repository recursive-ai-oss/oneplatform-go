package media_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"testing"

	"recursiveai.org/go/oneplatform/media"
)

// wave builds a mono 16-bit file holding the samples.
func wave(samples ...int16) []byte {
	le := binary.LittleEndian
	b := []byte("RIFF\x00\x00\x00\x00WAVEfmt \x10\x00\x00\x00")
	for _, v := range []uint16{1, 1} {
		b = le.AppendUint16(b, v)
	}
	b = le.AppendUint32(le.AppendUint32(b, 8000), 16000)
	b = le.AppendUint16(le.AppendUint16(b, 2), 16)
	b = le.AppendUint32(append(b, "data"...), uint32(2*len(samples)))
	for _, s := range samples {
		b = le.AppendUint16(b, uint16(s))
	}
	return b
}

func ExampleNewReader() {
	file := wave(16384, -16384)
	r, err := media.NewReader(bytes.NewReader(file), int64(len(file)))
	if err != nil {
		fmt.Println(err)
		return
	}
	defer r.Close()
	b, _ := r.ReadAudio()
	fmt.Println(r.Info().Audio.SampleRate, r.Info().Audio.Codec, b.Samples)
	_, err = r.ReadAudio()
	fmt.Println(err)
	// Output:
	// 8000 pcm-s16 [0.5 -0.5]
	// EOF
}

func TestHostileHeaders(t *testing.T) {
	for name, b := range map[string][]byte{
		"cut in the format": wave(1)[:28],
		"a chunk of 4 GiB":  append([]byte("RIFF\x00\x00\x00\x00WAVEfmt "), 0xff, 0xff, 0xff, 0xff),
		"a negative size":   append([]byte("caff\x00\x01\x00\x00free"), 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xf0),
		"no chunks":         []byte("FORM\x00\x00\x00\x00AIFF"),
	} {
		if _, err := media.NewReader(bytes.NewReader(b), int64(len(b))); !errors.Is(err, media.ErrDamaged) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func FuzzReader(f *testing.F) {
	f.Add(wave(1, 2, 3))
	f.Add([]byte("FORM\x00\x00\x00\x00AIFCCOMM\x00\x00\x00\x16"))
	f.Add([]byte("caff\x00\x01\x00\x00desc\x00\x00\x00\x00\x00\x00\x00 "))
	for _, name := range []string{"tone.mp3", "tone.flac", "tone.m4a", "tone.opus", "tone-opus.mp4", "chained.opus", "he.m4a", "he2.aac",
		"tone.ogg", "tone.oga", "live.webm", "flac.mka", "bframes.mkv"} {
		b, err := os.ReadFile("testdata/" + name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		r, err := media.NewReader(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			return
		}
		defer r.Close()
		for i := range 64 {
			if i == 32 {
				if err := r.Seek(r.Info().Duration / 2); err != nil {
					break
				}
			}
			if _, err := r.ReadAudio(); err == io.EOF || err != nil {
				break
			}
		}
	})
}
