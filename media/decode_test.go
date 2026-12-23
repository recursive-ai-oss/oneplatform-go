//go:build (darwin && !ios && (amd64 || arm64)) || windows || (linux && !android)

package media_test

import (
	"bytes"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"recursiveai.org/go/oneplatform/media"
)

func open(t *testing.T, name string) *media.Reader {
	t.Helper()
	r, err := media.Open("testdata/" + name)
	if err != nil {
		t.Fatal(name, err)
	}
	t.Cleanup(func() { r.Close() })
	return r
}

// pictures reads to the end and names the colour in the middle of each.
func pictures(t *testing.T, r *media.Reader) (colors string, times []time.Duration) {
	t.Helper()
	var f media.Frame
	for {
		err := r.ReadFrame(&f)
		if errors.Is(err, io.EOF) {
			return colors, times
		}
		if err != nil {
			t.Fatal(err)
		}
		if f.Width != 128 || f.Height != 96 || len(f.Pix) != 128*96*4 {
			t.Fatal("size", f.Width, f.Height, len(f.Pix))
		}
		p := f.Pix[(48*128+64)*4:]
		switch {
		case p[2] > 249 && p[1] < 6 && p[0] < 6:
			colors += "r"
		case p[0] > 249 && p[1] < 6 && p[2] < 6:
			colors += "b"
		default:
			t.Errorf("neither red nor blue: %v", p[:4])
			colors += "?"
		}
		if d := f.Duration - 100*time.Millisecond; d.Abs() > 2*time.Millisecond {
			t.Error("duration", f.Duration)
		}
		times = append(times, f.Time.Round(10*time.Millisecond))
	}
}

func TestPictures(t *testing.T) {
	if runtime.GOOS == "linux" {
		t.Skip("no picture codec is decoded here: see TestNoPictureDecoder")
	}
	for _, name := range []string{"colors.mp4", "rotated.mp4", "full.mp4", "deep.mp4"} {
		t.Run(name, func(t *testing.T) {
			r, err := media.Open("testdata/" + name)
			if name == "deep.mp4" && errors.Is(err, media.ErrUnsupported) {
				t.Skip(err) // Windows has H.265 only with an extension
			}
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			i := r.Info()
			rotation := 0
			if name == "rotated.mp4" {
				rotation = 90
			}
			if i.Audio != nil || i.Video == nil || i.Video.Rotation != rotation || math.Abs(i.Video.FrameRate-10) > 0.1 ||
				(i.Duration-time.Second).Abs() > 50*time.Millisecond {
				t.Fatalf("%+v %+v", i, i.Video)
			}
			if _, err := r.ReadAudio(); err != io.EOF {
				t.Error("sound of a silent file:", err)
			}
			if c, at := pictures(t, r); c != "rrrrrbbbbb" || at[0] != 0 || at[9] != 900*time.Millisecond {
				t.Error(c, at)
			}
			for _, seek := range []time.Duration{700, 750, 200} {
				if err := r.Seek(seek * time.Millisecond); err != nil {
					t.Fatal(err)
				}
				first := seek / 100
				if c, at := pictures(t, r); c != "rrrrrbbbbb"[first:] || at[0] != first*100*time.Millisecond {
					t.Error("seek", seek, c, at)
				}
			}
			if err := r.Seek(time.Hour); err != nil {
				t.Fatal(err)
			}
			if c, _ := pictures(t, r); c != "" {
				t.Error("pictures past the end:", c)
			}
		})
	}
}

// sound reads to the end.
func sound(t *testing.T, r *media.Reader) (samples []float32, first time.Duration) {
	t.Helper()
	first = -1
	for {
		b, err := r.ReadAudio()
		if errors.Is(err, io.EOF) {
			return samples, first
		}
		if err != nil {
			t.Fatal(err)
		}
		if first < 0 {
			first = b.Time
		}
		samples = append(samples, b.Samples...)
	}
}

func checkTone(t *testing.T, r *media.Reader) {
	t.Helper()
	a := r.Info().Audio
	if a == nil || a.SampleRate != 44100 || a.Channels != 2 {
		t.Fatalf("%+v", r.Info())
	}
	s, first := sound(t, r)
	// Half a second, give or take the encoder's padding.
	if n := len(s) / 2; n < 22050-200 || n > 22050+3600 || first.Abs() > 30*time.Millisecond {
		t.Error("frames", n, "from", first)
	}
	sum, crossings := 0.0, 0
	for i := 4000; i < 18000; i++ {
		sum += float64(s[2*i]) * float64(s[2*i])
		if s[2*i-2] < 0 && s[2*i] >= 0 {
			crossings++
		}
	}
	rms, hz := math.Sqrt(sum/14000), float64(crossings)*44100/14000
	if math.Abs(rms-0.25) > 0.03 || math.Abs(hz-440) > 5 {
		t.Error("rms", rms, "hz", hz)
	}
}

func TestSound(t *testing.T) {
	for name, codec := range map[string]string{"tone.m4a": "mp4a.40.2", "tone.mp3": "mp3", "tone.flac": "flac"} {
		t.Run(name, func(t *testing.T) {
			r := open(t, name)
			if got := r.Info().Audio.Codec; got != codec {
				t.Error("codec", got)
			}
			checkTone(t, r)
			if err := r.Seek(250 * time.Millisecond); err != nil {
				t.Fatal(err)
			}
			s, first := sound(t, r)
			if n := len(s) / 2; (first-250*time.Millisecond).Abs() > 30*time.Millisecond || n < 11025-1400 || n > 11025+3600 {
				t.Error("after a seek:", n, "from", first)
			}
		})
	}
}

// An MP3 is as long every time it is read: what its header says.
func TestMP3Length(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Media Foundation hands out the encoder's padding")
	}
	for range 30 {
		r := open(t, "tone.mp3")
		if s, _ := sound(t, r); len(s) != 2*22050 {
			t.Fatal(len(s) / 2)
		}
	}
}

func TestFromMemoryAndOverHTTP(t *testing.T) {
	b, err := os.ReadFile("testdata/tone.m4a")
	if err != nil {
		t.Fatal(err)
	}
	r, err := media.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	checkTone(t, r)
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ReadAudio(); !errors.Is(err, media.ErrClosed) {
		t.Error("after Close:", err)
	}
	if err := r.ReadFrame(new(media.Frame)); !errors.Is(err, media.ErrClosed) {
		t.Error("after Close:", err)
	}

	server := httptest.NewServer(http.FileServer(http.Dir("testdata")))
	defer server.Close()
	r, err = media.Open(server.URL + "/tone.m4a")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	checkTone(t, r)
	if _, err := media.Open(server.URL + "/no-such-file"); err == nil {
		t.Error("a missing URL opened")
	}
}

// A film whose pictures cannot be decoded says so and does not wait.
func TestNoPictureDecoder(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the system decodes pictures")
	}
	for _, name := range []string{"colors.mp4", "deep.mp4"} {
		r, err := media.Open("testdata/" + name)
		var codec *media.CodecError
		if !errors.As(err, &codec) || !errors.Is(err, media.ErrUnsupported) || codec.Codec == "" {
			t.Error(name, r, err)
		}
	}
}

// With sound beside them, the sound plays and the pictures are the error.
func TestSoundBesideUnknownPictures(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the system decodes pictures")
	}
	r := open(t, "film.mp4")
	if v := r.Info().Video; v == nil || v.Width != 64 || v.Height != 48 {
		t.Fatalf("%+v", r.Info())
	}
	checkTone(t, r)
	if err := r.ReadFrame(new(media.Frame)); !errors.Is(err, media.ErrUnsupported) {
		t.Error(err)
	}
	if err := r.Seek(100 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
}

// TestDamaged cuts each file short and overwrites parts of it: every result
// is an error or a short read, never a crash or a hang.
func TestDamaged(t *testing.T) {
	for _, name := range []string{"colors.mp4", "film.mp4", "tone.m4a", "tone.mp3", "tone.flac"} {
		whole, err := os.ReadFile("testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		var cases [][]byte
		for _, n := range []int{0, 1, 11, 12, 40, 200, len(whole) / 3, len(whole) / 2, len(whole) - 100, len(whole) - 1} {
			cases = append(cases, whole[:n])
		}
		for _, from := range []int{0, 32, len(whole) / 4, len(whole) / 2, len(whole) * 3 / 4} {
			b := bytes.Clone(whole)
			for i := from; i < min(from+256, len(b)); i++ {
				b[i] ^= byte(i*7 + 1)
			}
			cases = append(cases, b)
		}
		for i, b := range cases {
			t.Log(name, "case", i)
			path := filepath.Join(t.TempDir(), name)
			if err := os.WriteFile(path, b, 0o600); err != nil {
				t.Fatal(err)
			}
			r, err := media.Open(path)
			if err != nil {
				if !errors.Is(err, media.ErrDamaged) && !errors.Is(err, media.ErrUnsupported) {
					t.Error(name, i, "untyped:", err)
				}
				continue
			}
			var f media.Frame
			n := 0
			for ; n < 1000 && err == nil; n++ {
				_, err = r.ReadAudio()
			}
			if err != io.EOF && !errors.Is(err, media.ErrDamaged) && !errors.Is(err, media.ErrUnsupported) {
				t.Error(name, i, n, "sound:", err)
			}
			for n, err = 0, nil; n < 1000 && err == nil; n++ {
				err = r.ReadFrame(&f)
			}
			if err != io.EOF && !errors.Is(err, media.ErrDamaged) && !errors.Is(err, media.ErrUnsupported) {
				t.Error(name, i, n, "pictures:", err)
			}
			r.Seek(100 * time.Millisecond)
			r.ReadAudio()
			r.ReadFrame(&f)
			r.Close()
		}
	}
}
