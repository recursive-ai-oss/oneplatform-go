package audio

// The engine drives a system whose sound output is a queue that is polled, as
// those of Windows and macOS are. One goroutine, locked to its thread, owns the
// queue: it takes the calls of the device one at a time and, only while the
// queue plays, looks at it every few milliseconds. An idle or paused stream
// wakes nothing.

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"time"
)

// output is a system's queue of sound. The engine calls it from one thread.
type output interface {
	// put queues as many whole frames of p as there is room for.
	put(p []float32) (frames int, err error)
	// start plays the queue or goes on; stop halts it, keeping what is queued.
	start() error
	stop() error
	// reset discards what is queued and sets the position to zero. It is
	// called while stopped.
	reset() error
	setGain(float64) error
	// status is how many frames have been heard since the last reset, and how
	// many the queue still holds.
	status() (played int64, queued int, err error)
	close()
}

const (
	// A queue that is empty and whose clock has stopped has been heard, also
	// when the clock ends a few frames short.
	tailTime = 200 * time.Millisecond
	// A queue that holds sound and does not move for this long has lost its
	// device.
	stallTime = 5 * time.Second
)

type writing struct {
	p    []float32
	n    int // samples queued
	done chan error
}

type engine struct {
	rate, channels int
	period         time.Duration
	enough         int64 // frames queued before playing starts

	calls chan func()
	ended chan struct{}

	// Owned by the engine's goroutine.
	out             output
	writes          []*writing
	drains          []chan error
	written, played int64
	skew            int64 // of the system's clock: what passed with nothing to play
	queued          int
	running         bool
	primed          bool // started, and not run out or flushed since
	paused, muted   bool
	gain            float64
	moved           time.Time // when played or queued last changed
	quit            bool
	err             error // why the device was lost

	// The clock that heard reads without waiting.
	mu    sync.Mutex
	clock struct {
		frames, limit, told int64
		at                  time.Time
		advancing           bool
	}
}

// startEngine opens an output on the engine's own thread.
func startEngine(f Format, latency time.Duration, open func() (output, error)) (*engine, error) {
	e := &engine{
		rate:     f.Rate,
		channels: f.Channels,
		period:   min(max(latency/8, 5*time.Millisecond), 25*time.Millisecond),
		enough:   max(int64(latency)*int64(f.Rate)/int64(time.Second), 1),
		calls:    make(chan func()),
		ended:    make(chan struct{}),
		gain:     1,
	}
	opened := make(chan error, 1)
	go e.run(open, opened)
	if err := <-opened; err != nil {
		return nil, err
	}
	return e, nil
}

func (e *engine) run(open func() (output, error), opened chan<- error) {
	// The system's objects stay on one thread, which ends with the goroutine.
	runtime.LockOSThread()
	defer close(e.ended)
	out, err := open()
	opened <- err
	if err != nil {
		return
	}
	e.out = out
	timer := time.NewTimer(e.period)
	defer timer.Stop()
	for !e.quit {
		var tick <-chan time.Time
		if e.running {
			timer.Reset(e.period)
			tick = timer.C
		}
		select {
		case call := <-e.calls:
			call()
		case <-tick:
		}
		if !e.quit {
			e.pump()
		}
	}
}

// do runs f on the engine's goroutine.
func (e *engine) do(f func() error) error {
	reply := make(chan error, 1)
	select {
	case e.calls <- func() { reply <- f() }:
		return <-reply
	case <-e.ended:
		return ErrClosed
	}
}

// live is do for a call that needs the device.
func (e *engine) live(f func() error) error {
	return e.do(func() error {
		if e.err != nil {
			return e.err
		}
		if err := f(); err != nil {
			e.lose(err)
			return e.err
		}
		return nil
	})
}

// pump moves waiting samples into the queue, starts and stops it, and answers
// the writes and drains that are done.
func (e *engine) pump() {
	if e.err != nil {
		return
	}
	// Looking first counts a gap in the sound before more is queued behind it.
	if e.running {
		if err := e.look(); err != nil {
			e.lose(err)
			return
		}
	}
	for len(e.writes) > 0 {
		w := e.writes[0]
		n, err := e.out.put(w.p)
		if err != nil {
			e.lose(err)
			return
		}
		e.written += int64(n)
		w.p, w.n = w.p[n*e.channels:], w.n+n*e.channels
		if len(w.p) > 0 {
			if n > 0 {
				continue
			}
			break
		}
		w.done <- nil
		e.writes = e.writes[1:]
	}
	if err := e.look(); err != nil {
		e.lose(err)
		return
	}
	full := len(e.writes) > 0
	if !e.running && !e.paused && e.played < e.written &&
		(e.primed || full || len(e.drains) > 0 || e.written-e.played >= e.enough) {
		if err := e.out.start(); err != nil {
			e.lose(err)
			return
		}
		e.running, e.primed, e.moved = true, true, time.Now()
	}
	if e.running {
		switch still := time.Since(e.moved); {
		case e.queued == 0 && !full && (e.played >= e.written || still >= tailTime):
			if err := e.out.stop(); err != nil {
				e.lose(err)
				return
			}
			e.played = e.written
			e.running, e.primed = false, false
		case still >= stallTime:
			e.lose(errors.New("the device takes no more sound"))
			return
		}
	}
	if e.played >= e.written {
		e.answerDrains(nil)
	}
	e.publish()
}

// look reads how far the queue has come.
func (e *engine) look() error {
	played, queued, err := e.out.status()
	if err != nil {
		return err
	}
	played -= e.skew
	if played > e.written {
		// A clock that runs on while the queue is empty would count the gap as
		// sound heard.
		if queued == 0 {
			e.skew += played - e.written
		}
		played = e.written
	}
	played = max(played, e.played)
	if played != e.played || queued != e.queued {
		e.moved = time.Now()
	}
	e.played, e.queued = played, queued
	return nil
}

func (e *engine) publish() {
	e.mu.Lock()
	defer e.mu.Unlock()
	c := &e.clock
	advancing := e.running && e.played > 0
	// The system's clock steps; between steps the last reading is kept with
	// its own time, so that the position goes on.
	if e.played != c.frames || !advancing || !c.advancing {
		c.frames, c.at = e.played, time.Now()
	}
	c.limit, c.advancing = e.written, advancing
}

// lose gives the device up after it failed.
func (e *engine) lose(cause error) {
	e.err = fmt.Errorf("%w: %v", ErrDisconnected, cause)
	e.running = false
	e.publish()
	e.answerWrites(e.err)
	e.answerDrains(e.err)
	e.out.close()
	e.out = nil
}

func (e *engine) answerWrites(err error) {
	for _, w := range e.writes {
		w.done <- err
	}
	e.writes = nil
}

func (e *engine) answerDrains(err error) {
	for _, d := range e.drains {
		d <- err
	}
	e.drains = nil
}

func (e *engine) write(p []float32) (int, error) {
	w := &writing{p: p, done: make(chan error, 1)}
	err := e.do(func() error {
		if e.err != nil {
			return e.err
		}
		e.writes = append(e.writes, w)
		return nil
	})
	if err != nil {
		return 0, err
	}
	err = <-w.done
	return w.n, err
}

func (e *engine) pause(paused bool) error {
	return e.live(func() error {
		e.paused = paused
		if !paused || !e.running {
			return nil // pump starts it again
		}
		if err := e.out.stop(); err != nil {
			return err
		}
		e.running = false
		if err := e.look(); err != nil {
			return err
		}
		e.publish()
		return nil
	})
}

func (e *engine) flush() error {
	return e.live(func() error {
		e.answerWrites(ErrFlushed)
		if e.running {
			if err := e.out.stop(); err != nil {
				return err
			}
			e.running = false
		}
		if err := e.out.reset(); err != nil {
			return err
		}
		e.written, e.played, e.skew, e.queued, e.primed = 0, 0, 0, 0, false
		e.mu.Lock()
		e.clock.frames, e.clock.limit, e.clock.told, e.clock.advancing = 0, 0, 0, false
		e.mu.Unlock()
		return nil
	})
}

func (e *engine) drain(ctx context.Context) error {
	done := make(chan error, 1)
	err := e.do(func() error {
		if e.err != nil {
			return e.err
		}
		e.drains = append(e.drains, done)
		return nil
	})
	if err != nil {
		return err
	}
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		e.do(func() error {
			for i, d := range e.drains {
				if d == done {
					e.drains = append(e.drains[:i], e.drains[i+1:]...)
					break
				}
			}
			return nil
		})
		return ctx.Err()
	}
}

func (e *engine) level() error {
	if e.muted {
		return e.out.setGain(0)
	}
	return e.out.setGain(e.gain)
}

func (e *engine) volume(v float64) error {
	return e.live(func() error { e.gain = v; return e.level() })
}

func (e *engine) mute(muted bool) error {
	return e.live(func() error { e.muted = muted; return e.level() })
}

func (e *engine) heard() int64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	c := &e.clock
	n := c.frames
	if c.advancing {
		// No further than the next reading could be.
		since := min(time.Since(c.at), 2*e.period)
		n = min(n+int64(since)*int64(e.rate)/int64(time.Second), c.limit)
	}
	c.told = max(c.told, n)
	return c.told
}

func (e *engine) close() error {
	e.do(func() error {
		e.quit = true
		e.answerWrites(ErrClosed)
		e.answerDrains(ErrClosed)
		if e.out != nil {
			e.out.close()
			e.out = nil
		}
		return nil
	})
	<-e.ended
	return nil
}
