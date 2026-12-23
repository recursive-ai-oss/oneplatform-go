//go:build windows || (darwin && !ios)

package audio_test

// These tests play on the default output device. Everything they play is
// silence, at a volume of zero, and they change no setting of the system.

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"recursiveai.org/go/oneplatform/audio"
)

func openSilent(t *testing.T, f audio.Format) *audio.Stream {
	t.Helper()
	s, err := audio.Open(f, audio.WithAppName("audio test"))
	if errors.Is(err, audio.ErrNoServer) {
		t.Skip(err)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if err := s.SetVolume(0); err != nil {
		t.Fatal(err)
	}
	return s
}

// waitPast waits for the position to pass at. A device may take seconds to
// start or to go on, above all on a loaded or virtual machine; five seconds is
// also what a stream allows its device before giving it up.
func waitPast(t *testing.T, s *audio.Stream, at time.Duration) {
	t.Helper()
	start := time.Now()
	for s.Position() <= at {
		if time.Since(start) > 5*time.Second {
			t.Fatalf("the position is %v after %v, and should have passed %v", s.Position(), time.Since(start), at)
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Logf("the position passed %v after %v", at, time.Since(start))
}

// A device that has been idle can take seconds to start, so the first wait is
// for the position to move, within a bound; the rate is judged from there.
func TestDevicePlay(t *testing.T) {
	s := openSilent(t, audio.Format{Rate: 48000, Channels: 2})
	second := make([]float32, 2*48000)
	start := time.Now()
	written := make(chan error, 1)
	var wrote time.Duration
	go func() {
		n, err := s.Write(second)
		wrote = time.Since(start)
		if err == nil && n != len(second) {
			err = io.ErrShortWrite
		}
		written <- err
	}()
	for s.Position() == 0 {
		if time.Since(start) > 5*time.Second {
			t.Fatal("the position has not moved after", time.Since(start))
		}
		time.Sleep(2 * time.Millisecond)
	}
	moved := time.Since(start)
	if err := <-written; err != nil {
		t.Fatal(err)
	}
	at, after := s.Position(), time.Since(start)
	t.Logf("position first moved after %v, wrote a second in %v, position %v after %v", moved, wrote, at, after)
	// The write waits for room, so all but the latency has been taken.
	if took := wrote - moved; took < 600*time.Millisecond || took > 1300*time.Millisecond {
		t.Error("backpressure", took)
	}
	if at < 600*time.Millisecond || at > after {
		t.Error("position does not follow what is heard", at, after)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	took := time.Since(start) - moved
	t.Logf("drained %v after the position first moved", took)
	if got := s.Position(); got != time.Second || took < 850*time.Millisecond || took > 1500*time.Millisecond {
		t.Error("drain", got, took)
	}
	// A stream that ran out plays again.
	if _, err := s.Write(second[:2*4800]); err != nil {
		t.Fatal(err)
	}
	if err := s.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	if got := s.Position(); got != 1100*time.Millisecond {
		t.Error("position after running out", got)
	}
}

func TestDevicePauseFlush(t *testing.T) {
	s := openSilent(t, audio.Format{Rate: 44100, Channels: 2})
	begin := time.Now()
	done := make(chan error, 1)
	go func() {
		_, err := s.Write(make([]float32, 2*5*44100))
		done <- err
	}()
	waitPast(t, s, 100*time.Millisecond)
	for _, err := range []error{s.Pause(), s.SetMuted(true), s.SetMuted(false)} {
		if err != nil {
			t.Fatal(err)
		}
	}
	at := s.Position()
	// A busy machine sleeps longer than asked, so the clock is the limit.
	played := time.Since(begin)
	time.Sleep(300 * time.Millisecond)
	still := s.Position()
	t.Logf("paused at %v, and %v after 300 ms still paused", at, still)
	if still != at || at > played+50*time.Millisecond {
		t.Error("paused position", at, still)
	}
	begin = time.Now()
	if err := s.Resume(); err != nil {
		t.Fatal(err)
	}
	waitPast(t, s, at+150*time.Millisecond)
	got := s.Position()
	played = time.Since(begin)
	// A stream that had played on under the pause would be there at once, far
	// ahead of the time since Resume.
	if got-at > played+50*time.Millisecond {
		t.Error("position after resume", at, got)
	}
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, audio.ErrFlushed) {
		t.Fatal(err)
	}
	if got := s.Position(); got != 0 {
		t.Error("position after flush", got)
	}
	if _, err := s.Write(make([]float32, 2*22050)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	if got := s.Position(); got != 500*time.Millisecond {
		t.Error("position after drain", got)
	}
}

func TestDeviceFormats(t *testing.T) {
	for _, f := range []audio.Format{{Rate: 8000, Channels: 1}, {Rate: 22050, Channels: 1}, {Rate: 48000, Channels: 3}, {Rate: 48000, Channels: 4}, {Rate: 48000, Channels: 5}, {Rate: 48000, Channels: 6}, {Rate: 48000, Channels: 7}, {Rate: 96000, Channels: 8}, {Rate: 192000, Channels: 2}, {Rate: 1000, Channels: 1}, {Rate: 384000, Channels: 2}} {
		s, err := audio.Open(f)
		if errors.Is(err, audio.ErrNoServer) {
			t.Skip(err)
		}
		if err != nil {
			// The ends of the range are the system's to refuse.
			if errors.Is(err, audio.ErrUnsupported) && (f.Rate < 8000 || f.Rate > 192000) {
				t.Log(f, err)
				continue
			}
			t.Error(f, err)
			continue
		}
		s.SetVolume(0)
		start := time.Now()
		_, err = s.Write(make([]float32, f.Rate/4*f.Channels))
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		if err == nil {
			err = s.Drain(ctx)
		}
		cancel()
		t.Log(f, time.Since(start))
		if took := time.Since(start); err != nil || took < 200*time.Millisecond || took > time.Second {
			t.Error(f, took, err)
		}
		s.Close()
	}
}

// A paused stream has no work: the processor time of the whole process stays
// near nothing.
func TestDeviceIdle(t *testing.T) {
	s := openSilent(t, audio.Format{Rate: 48000, Channels: 2})
	go s.Write(make([]float32, 2*48000))
	time.Sleep(200 * time.Millisecond)
	if err := s.Pause(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	before := processorTime(t)
	time.Sleep(2 * time.Second)
	used := processorTime(t) - before
	t.Log("processor time over 2 s paused:", used)
	if used > 100*time.Millisecond {
		t.Error("a paused stream uses the processor", used)
	}
}
