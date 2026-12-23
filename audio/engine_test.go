package audio

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"
)

// fakeOutput is a queue of 100 frames that the test plays by hand.
type fakeOutput struct {
	mu             sync.Mutex
	queued, played int
	samples        []float32
	running        bool
	starts, resets int
	looks          int
	gain           float64
	fail           error
	closed         bool
}

const fakeSize = 100

func (f *fakeOutput) put(p []float32) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := min(len(p), fakeSize-f.queued)
	f.queued += n
	f.samples = append(f.samples, p[:n]...)
	return n, f.fail
}
func (f *fakeOutput) start() error {
	f.set(func() { f.running = true; f.starts++ })
	return nil
}
func (f *fakeOutput) stop() error { f.set(func() { f.running = false }); return nil }
func (f *fakeOutput) reset() error {
	f.set(func() { f.queued, f.played = 0, 0; f.resets++ })
	return nil
}
func (f *fakeOutput) setGain(v float64) error { f.set(func() { f.gain = v }); return nil }
func (f *fakeOutput) status() (int64, int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.looks++
	return int64(f.played), f.queued, f.fail
}
func (f *fakeOutput) close() { f.set(func() { f.closed = true }) }

func (f *fakeOutput) set(change func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change()
}

// play consumes up to n queued frames.
func (f *fakeOutput) play(n int) {
	f.set(func() {
		n = min(n, f.queued)
		f.queued -= n
		f.played += n
	})
}

func (f *fakeOutput) get(read func() bool) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return read()
}

func fakeStream(t *testing.T, out *fakeOutput) *Stream {
	t.Helper()
	// 1000 frames a second and 100 ms of latency: the queue is what fills.
	s, err := open(Format{Rate: 1000, Channels: 1}, func(f Format, c config) (device, error) {
		return startEngine(f, c.latency, func() (output, error) { return out, nil })
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("never: " + what)
		}
	}
}

func ramp(n int) []float32 {
	p := make([]float32, n)
	for i := range p {
		p[i] = float32(i)
	}
	return p
}

func TestEngineWritesWithBackpressureAndDrains(t *testing.T) {
	out := &fakeOutput{}
	s := fakeStream(t, out)
	if n, err := s.Write(ramp(40)); n != 40 || err != nil {
		t.Fatal(n, err)
	}
	if out.get(func() bool { return out.running }) {
		t.Error("playing started before enough was queued")
	}
	done := make(chan error, 1)
	go func() {
		_, err := s.Write(ramp(150))
		done <- err
	}()
	until(t, "start on a full queue", func() bool { return out.get(func() bool { return out.running && out.queued == fakeSize }) })
	select {
	case err := <-done:
		t.Fatal("wrote more than there was room for", err)
	case <-time.After(20 * time.Millisecond):
	}
	out.play(100)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	drained := make(chan error, 1)
	go func() { drained <- s.Drain(context.Background()) }()
	select {
	case err := <-drained:
		t.Fatal("drained early", err)
	case <-time.After(20 * time.Millisecond):
	}
	out.play(100)
	if err := <-drained; err != nil {
		t.Fatal(err)
	}
	if got := s.Position(); got != 190*time.Millisecond {
		t.Error("position", got)
	}
	if out.get(func() bool { return out.running }) {
		t.Error("running with nothing to play")
	}
	if !slices.Equal(out.samples, append(ramp(40), ramp(150)...)) {
		t.Error("the samples differ")
	}
}

func TestEngineDrainStartsAShortSound(t *testing.T) {
	out := &fakeOutput{}
	s := fakeStream(t, out)
	s.Write(ramp(5))
	go func() {
		until(t, "start", func() bool { return out.get(func() bool { return out.running }) })
		out.play(5)
	}()
	if err := s.Drain(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestEnginePauseIsIdle(t *testing.T) {
	out := &fakeOutput{}
	s := fakeStream(t, out)
	s.Write(ramp(100))
	until(t, "start", func() bool { return out.get(func() bool { return out.running }) })
	out.play(30)
	until(t, "30 frames", func() bool { return s.Position() >= 30*time.Millisecond })
	if err := s.Pause(); err != nil {
		t.Fatal(err)
	}
	at, looks := s.Position(), 0
	out.get(func() bool { looks = out.looks; return true })
	time.Sleep(100 * time.Millisecond)
	if got := s.Position(); got != at {
		t.Error("position moved while paused", at, got)
	}
	out.get(func() bool {
		if out.running || out.looks > looks+1 {
			t.Error("a paused stream polls", out.running, out.looks-looks)
		}
		return true
	})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if err := s.Drain(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Error("drain of a paused stream", err)
	}
	if err := s.Resume(); err != nil {
		t.Fatal(err)
	}
	until(t, "resume", func() bool { return out.get(func() bool { return out.running }) })
}

func TestEngineRunsOut(t *testing.T) {
	out := &fakeOutput{}
	s := fakeStream(t, out)
	s.Write(ramp(100))
	until(t, "start", func() bool { return out.get(func() bool { return out.running }) })
	out.play(100)
	until(t, "stop", func() bool { return out.get(func() bool { return !out.running }) })
	if got := s.Position(); got != 100*time.Millisecond {
		t.Error("position", got)
	}
	// Playing waits for enough to be queued again.
	s.Write(ramp(10))
	time.Sleep(20 * time.Millisecond)
	if out.get(func() bool { return out.running }) {
		t.Error("started on a few frames")
	}
}

func TestEngineClockEndsShort(t *testing.T) {
	out := &fakeOutput{}
	s := fakeStream(t, out)
	s.Write(ramp(100))
	go func() {
		until(t, "start", func() bool { return out.get(func() bool { return out.running }) })
		out.set(func() { out.queued, out.played = 0, 97 })
	}()
	if err := s.Drain(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := s.Position(); got != 100*time.Millisecond {
		t.Error("position", got)
	}
}

// Some clocks run on while there is nothing to play.
func TestEngineClockRunsOn(t *testing.T) {
	out := &fakeOutput{}
	s := fakeStream(t, out)
	s.Write(ramp(100))
	until(t, "start", func() bool { return out.get(func() bool { return out.running }) })
	out.set(func() { out.queued, out.played = 0, 130 })
	until(t, "stop", func() bool { return out.get(func() bool { return !out.running }) })
	if got := s.Position(); got != 100*time.Millisecond {
		t.Fatal("position", got)
	}
	s.Write(ramp(100))
	until(t, "start again", func() bool { return out.get(func() bool { return out.running }) })
	out.set(func() { out.queued, out.played = 50, 180 })
	until(t, "50 frames more", func() bool { return s.Position() >= 150*time.Millisecond })
	time.Sleep(100 * time.Millisecond)
	if got := s.Position(); got > 175*time.Millisecond {
		t.Error("the gap was counted", got)
	}
}

func TestEngineFlush(t *testing.T) {
	out := &fakeOutput{}
	s := fakeStream(t, out)
	type result struct {
		n   int
		err error
	}
	done := make(chan result, 1)
	go func() {
		n, err := s.Write(ramp(150))
		done <- result{n, err}
	}()
	until(t, "a full queue", func() bool { return out.get(func() bool { return out.running }) })
	out.play(20)
	until(t, "20 frames", func() bool { return s.Position() >= 20*time.Millisecond })
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	if r := <-done; r.n != 120 || !errors.Is(r.err, ErrFlushed) {
		t.Error("the waiting write", r.n, r.err)
	}
	if got := s.Position(); got != 0 {
		t.Error("position after flush", got)
	}
	if !out.get(func() bool { return out.resets == 1 && !out.running }) {
		t.Error("the queue was not reset")
	}
}

func TestEngineVolumeAndMute(t *testing.T) {
	out := &fakeOutput{}
	s := fakeStream(t, out)
	for _, step := range []struct {
		err  func() error
		want float64
	}{
		{func() error { return s.SetVolume(0.5) }, 0.5},
		{func() error { return s.SetMuted(true) }, 0},
		{func() error { return s.SetVolume(0.25) }, 0},
		{func() error { return s.SetMuted(false) }, 0.25},
	} {
		if err := step.err(); err != nil {
			t.Fatal(err)
		}
		if !out.get(func() bool { return out.gain == step.want }) {
			t.Error("gain", out.gain, "want", step.want)
		}
	}
}

func TestEngineLostDevice(t *testing.T) {
	first, second := &fakeOutput{}, &fakeOutput{}
	outs := []*fakeOutput{first, second}
	s, err := open(Format{Rate: 1000, Channels: 1}, func(f Format, c config) (device, error) {
		o := outs[0]
		outs = outs[1:]
		return startEngine(f, c.latency, func() (output, error) { return o, nil })
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.SetVolume(0.5)
	done := make(chan error, 1)
	go func() {
		_, err := s.Write(ramp(150))
		done <- err
	}()
	until(t, "start", func() bool { return first.get(func() bool { return first.running }) })
	first.set(func() { first.fail = errors.New("unplugged") })
	if err := <-done; !errors.Is(err, ErrDisconnected) {
		t.Fatal(err)
	}
	if !first.get(func() bool { return first.closed }) {
		t.Error("the lost device was not closed")
	}
	if _, err := s.Write(ramp(10)); err != nil {
		t.Fatal(err)
	}
	if !second.get(func() bool { return second.gain == 0.5 && second.queued == 10 }) {
		t.Error("the new device", second.gain, second.queued)
	}
}

func TestEngineClose(t *testing.T) {
	out := &fakeOutput{}
	s := fakeStream(t, out)
	done := make(chan error, 1)
	go func() {
		_, err := s.Write(ramp(150))
		done <- err
	}()
	until(t, "a full queue", func() bool { return out.get(func() bool { return out.running }) })
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, ErrClosed) {
		t.Error(err)
	}
	if !out.get(func() bool { return out.closed }) {
		t.Error("the device was not closed")
	}
}

func TestEngineNoDevice(t *testing.T) {
	_, err := startEngine(Format{Rate: 1000, Channels: 1}, time.Second, func() (output, error) { return nil, ErrNoServer })
	if !errors.Is(err, ErrNoServer) {
		t.Fatal(err)
	}
}
