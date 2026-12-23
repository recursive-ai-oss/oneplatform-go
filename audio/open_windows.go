package audio

import (
	"errors"
	"fmt"
	"time"

	win "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

// speakers names, for 1 to 8 channels, the speakers in the order of WAVE.
var speakers = [9]uint32{0, 0x4, 0x3, 0x7, 0x33, 0x37, 0x3f, 0x70f, 0x63f}

type wasapi struct{ a *win.AudioOutput }

func (w wasapi) put(p []float32) (int, error) { return w.a.Write(p) }
func (w wasapi) start() error                 { return w.a.Start() }
func (w wasapi) stop() error                  { return w.a.Stop() }
func (w wasapi) reset() error                 { return w.a.Reset() }
func (w wasapi) setGain(v float64) error      { return w.a.SetVolume(float32(v)) }
func (w wasapi) close()                       { w.a.Close() }

func (w wasapi) status() (int64, int, error) {
	queued, err := w.a.Padding()
	if err != nil {
		return 0, 0, err
	}
	played, err := w.a.Position()
	return played, queued, err
}

func openDevice(f Format, c config) (device, error) {
	// A buffer that is polled must hold more than a few of the system's
	// periods of 10 ms.
	buffer := max(c.latency, 30*time.Millisecond)
	return startEngine(f, buffer, func() (output, error) {
		a, err := win.OpenAudioOutput(win.AudioConfig{
			Rate: f.Rate, Channels: f.Channels, ChannelMask: speakers[f.Channels],
			BufferHNS: int64(buffer / 100), Name: c.app,
		})
		switch {
		case errors.Is(err, win.ErrAudioFormat):
			return nil, fmt.Errorf("%w: %v", ErrUnsupported, err)
		case err != nil:
			return nil, fmt.Errorf("%w: %v", ErrNoServer, err)
		}
		return wasapi{a}, nil
	})
}
