//go:build darwin && !ios && (amd64 || arm64)

package audio

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"time"

	"recursiveai.org/go/oneplatform/internal/ffi/darwin"
)

const queueBuffers = 8

// audioQueue fills the buffers of an Audio Queue and keeps their count.
type audioQueue struct {
	f    Format
	size int // frames of one buffer
	gain float32
	q    *darwin.AudioQueue

	held    [queueBuffers]int // frames the queue has in each buffer
	current int               // the buffer being filled, or -1
	filled  int               // frames in it
	played  int64             // the furthest the timeline has been seen
	checked time.Time         // when the device was last looked for
}

// channelBitmap names the speakers of more than two channels in the order of
// WAVE; one and two need no layout.
var channelBitmap = [9]uint32{3: 0x7, 4: 0x33, 5: 0x37, 6: 0x3f, 7: 0x70f, 8: 0x63f}

func (a *audioQueue) create() error {
	q, err := darwin.NewAudioQueue(a.f.Rate, a.f.Channels, channelBitmap[a.f.Channels], queueBuffers, a.size*a.f.Channels*4)
	if err != nil {
		return err
	}
	if err := q.SetVolume(a.gain); err != nil {
		q.Dispose()
		return err
	}
	a.q = q
	a.held, a.current, a.filled = [queueBuffers]int{}, -1, 0
	a.played = 0
	return nil
}

// collect takes back the buffers the queue is done with and reads the clock.
// It returns how many frames the queue and the buffer being filled hold.
func (a *audioQueue) collect() (queued, buffers int) {
	for i := range a.held {
		if a.held[i] > 0 && a.q.Done(i) {
			a.held[i] = 0
		}
		if a.held[i] > 0 {
			queued, buffers = queued+a.held[i], buffers+1
		}
	}
	if t, ok := a.q.SampleTime(); ok && t > float64(a.played) && t < 1<<62 {
		a.played = int64(t)
	}
	return queued + a.filled, buffers
}

// commit hands the buffer being filled to the queue.
func (a *audioQueue) commit() error {
	if a.current < 0 || a.filled == 0 {
		return nil
	}
	if err := a.q.Enqueue(a.current, a.filled*a.f.Channels*4); err != nil {
		return err
	}
	a.held[a.current] = a.filled
	a.current, a.filled = -1, 0
	return nil
}

func (a *audioQueue) put(p []float32) (int, error) {
	a.collect()
	ch := a.f.Channels
	n := 0
	for len(p) >= ch {
		if a.current < 0 {
			for i := range a.held {
				if a.held[i] == 0 {
					a.current = i
					break
				}
			}
			if a.current < 0 {
				break
			}
		}
		frames := min(len(p)/ch, a.size-a.filled)
		b := a.q.Buffer(a.current)
		if len(b) < a.size*ch*4 {
			return n, errors.New("a sound buffer of the wrong size")
		}
		b = b[a.filled*ch*4:]
		for i, v := range p[:frames*ch] {
			binary.LittleEndian.PutUint32(b[4*i:], math.Float32bits(v))
		}
		p, n, a.filled = p[frames*ch:], n+frames, a.filled+frames
		if a.filled == a.size {
			if err := a.commit(); err != nil {
				return n, err
			}
		}
	}
	return n, nil
}

func (a *audioQueue) start() error {
	if err := a.commit(); err != nil {
		return err
	}
	return a.q.Start()
}

func (a *audioQueue) stop() error { return a.q.Pause() }

// reset makes a new queue: the old one's timeline cannot be set back.
func (a *audioQueue) reset() error {
	a.q.Dispose()
	a.q = nil
	return a.create()
}

func (a *audioQueue) setGain(v float64) error {
	a.gain = float32(v)
	return a.q.SetVolume(a.gain)
}

func (a *audioQueue) status() (int64, int, error) {
	queued, buffers := a.collect()
	// A buffer that is not full goes out before the queue runs dry.
	if buffers <= 1 && a.filled > 0 {
		if err := a.commit(); err != nil {
			return 0, 0, err
		}
	}
	// The queue follows the default device; with none it has lost its way out.
	if time.Since(a.checked) > 500*time.Millisecond {
		a.checked = time.Now()
		if ok, err := darwin.HasAudioOutput(); !ok {
			return 0, 0, fmt.Errorf("no output device: %v", err)
		}
	}
	return a.played, queued, nil
}

func (a *audioQueue) close() {
	if a.q != nil {
		a.q.Dispose()
		a.q = nil
	}
}

// openDevice plays through an Audio Queue. The system's volume control has no
// entry for each program, so the names given are not used.
func openDevice(f Format, c config) (device, error) {
	// A queue needs a few buffers ahead of the device to run smoothly.
	latency := max(c.latency, 40*time.Millisecond)
	size := max(int(int64(latency)*int64(f.Rate)/int64(time.Second))/queueBuffers, 16)
	return startEngine(f, latency, func() (output, error) {
		if ok, err := darwin.HasAudioOutput(); !ok {
			if err == nil {
				return nil, ErrNoServer
			}
			return nil, fmt.Errorf("%w: %v", ErrNoServer, err)
		}
		a := &audioQueue{f: f, size: size, gain: 1}
		switch err := a.create(); {
		case errors.Is(err, darwin.ErrAudioFormat):
			return nil, fmt.Errorf("%w: %v", ErrUnsupported, err)
		case err != nil:
			return nil, fmt.Errorf("%w: %v", ErrNoServer, err)
		}
		return a, nil
	})
}
