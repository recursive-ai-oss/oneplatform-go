package audio

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync"
	"time"

	"recursiveai.org/go/oneplatform/audio/internal/pulse"
)

var (
	// ErrUnsupported means sound output is not built for this system, or the
	// format asked for is not one it can play.
	ErrUnsupported = fmt.Errorf("audio: not supported: %w", errors.ErrUnsupported)
	// ErrNoServer means no sound server or device could be reached.
	ErrNoServer = pulse.ErrNoServer
	// ErrDisconnected means the stream lost its server or device. The next
	// [Stream.Write] tries to connect again.
	ErrDisconnected = pulse.ErrDisconnected
	// ErrFlushed is returned by a [Stream.Write] that was waiting when
	// [Stream.Flush] discarded what was queued: the rest of its samples are
	// stale and were not queued.
	ErrFlushed = pulse.ErrFlushed
	// ErrClosed is returned by a stream that was closed.
	ErrClosed = errors.New("audio: stream closed")
)

// Format describes the samples a stream takes: interleaved float32, nominally
// in [-1, 1].
type Format struct {
	// Rate is in frames per second, 1000 to 384000. The system resamples
	// when its device runs at another rate.
	Rate int
	// Channels is 1 to 8, interleaved in the order of WAVE, by count: mono;
	// left, right; left, right, centre; left, right, back left, back right;
	// left, right, centre, back left, back right; then with the low frequency
	// channel fourth: 6 ends in back left and right, 7 in back centre and side
	// left and right, 8 in back left and right and side left and right.
	Channels int
}

type config struct {
	app, name string
	latency   time.Duration
	server    string
}

// Option configures [Open].
type Option func(*config)

// WithAppName names the program to the system's volume control. The default is
// the name of the executable.
func WithAppName(name string) Option { return func(c *config) { c.app = name } }

// WithName names the stream, such as the title of what plays. The default is
// the program's name.
func WithName(name string) Option { return func(c *config) { c.name = name } }

// WithLatency asks for about this much sound to be queued ahead of what is
// heard. More survives a busy machine better; less makes pause, seek and volume
// changes take effect sooner. The default is 100 ms, and values are held
// between 10 ms and 2 s.
func WithLatency(d time.Duration) Option { return func(c *config) { c.latency = d } }

// WithServer names the sound server, in the form the PULSE_SERVER variable has
// (a socket path or "unix:" and a path). It is used on Linux only, where the
// default is that variable, else pulse/native under XDG_RUNTIME_DIR.
func WithServer(address string) Option { return func(c *config) { c.server = address } }

// device is one connection to the system's sound output. Its methods are safe
// for concurrent use.
type device interface {
	// write queues whole frames, waiting for room, and returns how many
	// samples it took. It returns ErrFlushed when flush ran while it waited.
	write(p []float32) (int, error)
	pause(bool) error
	flush() error
	drain(context.Context) error
	volume(v float64) error
	mute(bool) error
	// heard is how many frames have been heard since the device was opened or
	// last flushed. It does not wait for the server.
	heard() int64
	close() error
}

// Stream is one sound being played. Several streams play at once, mixed by the
// system. One goroutine writes; the other methods may be called from any, also
// while a Write waits.
type Stream struct {
	format Format
	cfg    config
	open   func(Format, config) (device, error)

	dialing sync.Mutex

	mu     sync.Mutex
	dev    device // nil after the connection was lost
	closed bool
	paused bool
	muted  bool
	gain   float64
	// base is the frames counted as heard before dev was opened, and written
	// the frames queued since the last flush.
	base, written int64
}

// Open connects to the system's sound output. The stream is silent until
// samples are written.
func Open(f Format, opts ...Option) (*Stream, error) {
	return open(f, openDevice, opts)
}

func open(f Format, dial func(Format, config) (device, error), opts []Option) (*Stream, error) {
	if f.Rate < 1000 || f.Rate > 384000 || f.Channels < 1 || f.Channels > 8 {
		return nil, fmt.Errorf("%w: %d channels at %d frames per second", ErrUnsupported, f.Channels, f.Rate)
	}
	cfg := config{latency: 100 * time.Millisecond}
	for _, o := range opts {
		o(&cfg)
	}
	cfg.latency = min(max(cfg.latency, 10*time.Millisecond), 2*time.Second)
	dev, err := dial(f, cfg)
	if err != nil {
		return nil, err
	}
	return &Stream{format: f, cfg: cfg, open: dial, dev: dev, gain: 1}, nil
}

// Format returns the format the stream was opened with.
func (s *Stream) Format() Format { return s.format }

// device returns the connection, making a new one if the last was lost.
func (s *Stream) device() (device, error) {
	// mu is not held while connecting, so that Position never waits for a
	// server; dialing keeps two connections from being made.
	s.dialing.Lock()
	defer s.dialing.Unlock()
	s.mu.Lock()
	d, closed := s.dev, s.closed
	gain, muted, paused := s.gain, s.muted, s.paused
	s.mu.Unlock()
	switch {
	case closed:
		return nil, ErrClosed
	case d != nil:
		return d, nil
	}
	d, err := s.open(s.format, s.cfg)
	if err != nil {
		return nil, err
	}
	if gain != 1 {
		err = d.volume(gain)
	}
	if err == nil && muted {
		err = d.mute(true)
	}
	if err == nil && paused {
		err = d.pause(true)
	}
	if err != nil {
		d.close()
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		d.close()
		return nil, ErrClosed
	}
	s.dev = d
	return d, nil
}

// lost drops d after it failed, keeping the position.
func (s *Stream) lost(d device, err error) error {
	if !errors.Is(err, ErrDisconnected) {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	if s.dev == d {
		// What was queued is gone: it counts as passed, so that the position
		// keeps step with what the caller has written.
		s.base = s.written
		s.dev = nil
		d.close()
	}
	return err
}

// Write queues samples, a whole number of frames, and waits while the queue is
// full. It returns how many samples it queued. Playing starts once enough is
// queued, or at [Stream.Drain].
func (s *Stream) Write(samples []float32) (int, error) {
	if len(samples)%s.format.Channels != 0 {
		return 0, fmt.Errorf("audio: %d samples are not whole frames of %d channels", len(samples), s.format.Channels)
	}
	d, err := s.device()
	if err != nil {
		return 0, err
	}
	n, err := d.write(samples)
	s.mu.Lock()
	if s.dev == d && !errors.Is(err, ErrFlushed) {
		s.written += int64(n / s.format.Channels)
	}
	s.mu.Unlock()
	if err != nil {
		err = s.lost(d, err)
	}
	return n, err
}

// current applies f to the connection, if there is one: a stream without one
// takes its settings when it connects.
func (s *Stream) current(set func(), f func(device) error) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ErrClosed
	}
	set()
	d := s.dev
	s.mu.Unlock()
	if d == nil {
		return nil
	}
	if err := f(d); err != nil {
		return s.lost(d, err)
	}
	return nil
}

// Pause stops the sound where it is, keeping what is queued. A paused stream
// uses no processor time.
func (s *Stream) Pause() error {
	return s.current(func() { s.paused = true }, func(d device) error { return d.pause(true) })
}

// Resume goes on after [Stream.Pause].
func (s *Stream) Resume() error {
	return s.current(func() { s.paused = false }, func(d device) error { return d.pause(false) })
}

// Flush discards what is queued and sets the position to zero, as after a seek.
func (s *Stream) Flush() error {
	return s.current(func() { s.base, s.written = 0, 0 }, device.flush)
}

// SetVolume scales the stream: 0 is silence and 1, the default, is unchanged.
// Values outside that range are held to it.
func (s *Stream) SetVolume(v float64) error {
	if math.IsNaN(v) {
		return fmt.Errorf("audio: volume is not a number")
	}
	v = min(max(v, 0), 1)
	return s.current(func() { s.gain = v }, func(d device) error { return d.volume(v) })
}

// SetMuted silences the stream without losing its volume.
func (s *Stream) SetMuted(muted bool) error {
	return s.current(func() { s.muted = muted }, func(d device) error { return d.mute(muted) })
}

// Position is how far into the written sound the listener is: the time of the
// frames heard since [Open] or the last [Stream.Flush], with what the server and
// device hold back taken off. It is an estimate that does not wait, and stands
// still while the stream is paused or has run out of samples. Pictures that
// follow the sound are shown by this clock.
func (s *Stream) Position() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.base
	if s.dev != nil {
		n += s.dev.heard()
	}
	rate := int64(s.format.Rate)
	return time.Duration(n/rate)*time.Second + time.Duration(n%rate)*time.Second/time.Duration(rate)
}

// Drain waits until everything written has been heard. It returns ctx's error
// if that ends first. Draining a paused stream waits until it is resumed.
func (s *Stream) Drain(ctx context.Context) error {
	s.mu.Lock()
	d, closed := s.dev, s.closed
	s.mu.Unlock()
	switch {
	case closed:
		return ErrClosed
	case d == nil:
		return ErrDisconnected
	}
	if err := d.drain(ctx); err != nil {
		return s.lost(d, err)
	}
	return nil
}

// Close ends the stream at once, discarding what is queued; call
// [Stream.Drain] first to hear all of it. A waiting Write returns.
func (s *Stream) Close() error {
	s.mu.Lock()
	d, closed := s.dev, s.closed
	s.closed, s.dev = true, nil
	s.mu.Unlock()
	if closed || d == nil {
		return nil
	}
	return d.close()
}
