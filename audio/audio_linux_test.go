//go:build linux && !android

package audio_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"recursiveai.org/go/oneplatform/audio"
	"recursiveai.org/go/oneplatform/audio/internal/pulsetest"
)

func openTest(t *testing.T, s *pulsetest.Server) *audio.Stream {
	t.Helper()
	a, err := audio.Open(audio.Format{Rate: 48000, Channels: 2}, audio.WithServer("unix:"+s.Socket), audio.WithAppName("test"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	return a
}

// eventually waits for what the server or the stream does on its own goroutine.
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("never: " + what)
		}
	}
}

func TestPlay(t *testing.T) {
	srv := pulsetest.Start(t, 8*1000)
	a := openTest(t, srv)
	in := make([]float32, 2*3000)
	for i := range in {
		in[i] = float32(i%100) / 100
	}
	done := make(chan error, 1)
	go func() {
		_, err := a.Write(in)
		done <- err
	}()
	eventually(t, "the first window", func() bool { return len(srv.Samples()) == 2000 })
	select {
	case err := <-done:
		t.Fatal("wrote more than was asked for", err)
	case <-time.After(20 * time.Millisecond):
	}
	srv.Request(8 * 2000)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := a.Drain(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(srv.Samples(), in) {
		t.Error("the samples differ")
	}
	if got, want := a.Position(), 3000*time.Second/48000; got != want {
		t.Error("position after drain", got, want)
	}
	for _, err := range []error{a.SetVolume(0.125), a.SetMuted(true), a.Pause(), a.Resume(), a.Flush()} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if a.Position() != 0 {
		t.Error("position after flush", a.Position())
	}
	// An eighth of the amplitude is half the server's volume number.
	if b := srv.Body(37); string(b) != "L\x00\x00\x00\x07v\x02\x00\x00\x80\x00\x00\x00\x80\x00" {
		t.Errorf("volume message %q", b)
	}
}

// The position is what was sent less what the server and device still hold.
func TestPosition(t *testing.T) {
	srv := pulsetest.Start(t, 8*48000)
	a := openTest(t, srv)
	if _, err := a.Write(make([]float32, 2*48000)); err != nil {
		t.Fatal(err)
	}
	eventually(t, "all received", func() bool { return len(srv.Samples()) == 2*48000 })
	var p time.Duration
	eventually(t, "a position", func() bool { p = a.Position(); return p > 0 })
	// One second sent, 10 ms in the device, and playing on since the answer.
	if p < 990*time.Millisecond || p > time.Second {
		t.Error(p)
	}
	for range 50 {
		q := a.Position()
		if q < p || q > time.Second {
			t.Fatal("position went from", p, "to", q)
		}
		p = q
		time.Sleep(time.Millisecond)
	}
}

// A stream paused before anything asked for its position still knows it.
func TestPositionInPause(t *testing.T) {
	srv := pulsetest.Start(t, 8*48000)
	a := openTest(t, srv)
	if _, err := a.Write(make([]float32, 2*48000)); err != nil {
		t.Fatal(err)
	}
	if err := a.Pause(); err != nil {
		t.Fatal(err)
	}
	// One second sent and 10 ms in the device.
	if p := a.Position(); p != 990*time.Millisecond {
		t.Error(p)
	}
}

func TestFlushAndCloseEndAWaitingWrite(t *testing.T) {
	for _, c := range []struct {
		name string
		do   func(*audio.Stream) error
		want error
	}{{"flush", (*audio.Stream).Flush, audio.ErrFlushed}, {"close", (*audio.Stream).Close, audio.ErrDisconnected}} {
		t.Run(c.name, func(t *testing.T) {
			srv := pulsetest.Start(t, 80)
			a := openTest(t, srv)
			done := make(chan error, 1)
			go func() {
				_, err := a.Write(make([]float32, 2000))
				done <- err
			}()
			eventually(t, "writing", func() bool { return len(srv.Samples()) > 0 })
			if err := c.do(a); err != nil {
				t.Fatal(err)
			}
			if err := <-done; !errors.Is(err, c.want) && !errors.Is(err, audio.ErrClosed) {
				t.Error(err)
			}
		})
	}
}

// A server that goes away is an error once; the next write connects again,
// with the settings the stream had.
func TestServerRestart(t *testing.T) {
	srv := pulsetest.Start(t, 8*100)
	a := openTest(t, srv)
	if _, err := a.Write(make([]float32, 200)); err != nil {
		t.Fatal(err)
	}
	if err := a.SetMuted(true); err != nil {
		t.Fatal(err)
	}
	srv.Drop()
	if _, err := a.Write(make([]float32, 200)); !errors.Is(err, audio.ErrDisconnected) {
		t.Fatal(err)
	}
	before := len(srv.Commands())
	if _, err := a.Write(make([]float32, 200)); err != nil {
		t.Fatal(err)
	}
	// Authenticate, name, create, mute.
	if got := srv.Commands()[before:]; !slices.Equal(got, []uint32{8, 9, 3, 69}) {
		t.Error(got)
	}
	if p := a.Position(); p < 100*time.Second/48000 {
		t.Error("position fell back to", p)
	}
}

func TestNoServer(t *testing.T) {
	f := audio.Format{Rate: 48000, Channels: 2}
	if _, err := audio.Open(f, audio.WithServer("unix:"+t.TempDir()+"/none")); !errors.Is(err, audio.ErrNoServer) {
		t.Error(err)
	}
	t.Setenv("PULSE_SERVER", "")
	t.Setenv("PULSE_RUNTIME_PATH", "")
	t.Setenv("XDG_RUNTIME_DIR", "")
	if _, err := audio.Open(f); !errors.Is(err, audio.ErrNoServer) {
		t.Error(err)
	}
	if _, err := audio.Open(audio.Format{Rate: 48000, Channels: 9}); !errors.Is(err, audio.ErrUnsupported) {
		t.Error(err)
	}
}
