package media

import (
	"errors"
	"io"
	"slices"
	"testing"
	"time"
)

// fakeSound is 3 blocks of 100 mono frames at 1000 a second, starting at
// first; a sample's value is its frame.
type fakeSound struct {
	first time.Duration
	at    int
}

func (s *fakeSound) next() ([]float32, time.Duration, int, int, error) {
	if s.at >= 300 {
		return nil, 0, 1000, 1, io.EOF
	}
	b := make([]float32, 100)
	for i := range b {
		b[i] = float32(s.at + i)
	}
	at := s.first + time.Duration(s.at)*time.Millisecond
	s.at += 100
	return b, at, 1000, 1, nil
}

// start lands on the block before t, as a decoder lands on a key frame.
func (s *fakeSound) start(t time.Duration) error {
	s.at = max(int((t-s.first)/time.Millisecond)-30, 0) / 100 * 100
	return nil
}
func (s *fakeSound) close() {}

func TestSoundTimes(t *testing.T) {
	s, err := newAudio(&fakeSound{first: 20 * time.Millisecond}, 300*time.Millisecond, true)
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.read()
	if err != nil || b.Time != 0 || b.Samples[0] != 0 {
		t.Fatal("the first sample is not time zero:", b.Time, err)
	}
	if err := s.seek(150 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if b, err = s.read(); err != nil || b.Time != 150*time.Millisecond || b.Samples[0] != 150 || len(b.Samples) != 50 {
		t.Fatal("seek:", b.Time, len(b.Samples), err)
	}
	if err := s.seek(300 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if _, err := s.read(); !errors.Is(err, io.EOF) {
		t.Fatal("at the end:", err)
	}
}

// fakePictures shows ten pictures of 100 ms; seeking lands on the fifth.
type fakePictures struct{ at int }

func (s *fakePictures) next() (time.Duration, time.Duration, error) {
	if s.at == 10 {
		return 0, 0, io.EOF
	}
	s.at++
	return time.Duration(s.at-1) * 100 * time.Millisecond, 0, nil
}
func (s *fakePictures) convert(*Frame) error      { return nil }
func (s *fakePictures) start(time.Duration) error { s.at = 4; return nil }
func (s *fakePictures) close()                    {}

func TestPictureShownAtASeek(t *testing.T) {
	s, err := newVideo(&fakePictures{}, time.Second, 10, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		seek time.Duration
		want []int
	}{{700, []int{700, 800, 900}}, {750, []int{700, 800, 900}}, {1000, nil}} {
		if err := s.seek(c.seek * time.Millisecond); err != nil {
			t.Fatal(err)
		}
		var got []int
		var f Frame
		for s.read(&f) == nil {
			got = append(got, int(f.Time/time.Millisecond))
		}
		if !slices.Equal(got, c.want) {
			t.Error(c.seek, got)
		}
	}
}
