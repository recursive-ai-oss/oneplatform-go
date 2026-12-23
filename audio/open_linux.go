//go:build linux && !android

package audio

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"

	"recursiveai.org/go/oneplatform/audio/internal/pulse"
)

type pulseDevice struct{ *pulse.Stream }

func (d pulseDevice) write(p []float32) (int, error)  { return d.Write(p) }
func (d pulseDevice) pause(b bool) error              { return d.Pause(b) }
func (d pulseDevice) flush() error                    { return d.Flush() }
func (d pulseDevice) drain(ctx context.Context) error { return d.Drain(ctx) }
func (d pulseDevice) volume(v float64) error          { return d.SetVolume(v) }
func (d pulseDevice) mute(b bool) error               { return d.SetMuted(b) }
func (d pulseDevice) heard() int64                    { return d.Heard() }
func (d pulseDevice) close() error                    { return d.Close() }

func openDevice(f Format, c config) (device, error) {
	socket := serverSocket(c.server)
	if socket == "" {
		return nil, ErrNoServer
	}
	app := c.app
	if app == "" {
		app = filepath.Base(os.Args[0])
	}
	name := c.name
	if name == "" {
		name = app
	}
	s, err := pulse.Dial(pulse.Config{Socket: socket, Cookie: cookie(), App: app, Name: name,
		Rate: f.Rate, Channels: f.Channels, Latency: c.latency})
	if err != nil {
		return nil, err
	}
	return pulseDevice{s}, nil
}

// serverSocket finds the server's socket: the address given, else
// PULSE_SERVER, else the runtime directory's pulse/native. An address is a
// list of servers, of which the first local one is taken.
func serverSocket(address string) string {
	if address == "" {
		address = os.Getenv("PULSE_SERVER")
	}
	if address != "" {
		for _, a := range strings.Fields(address) {
			// {host}address names the machine the entry is for.
			if strings.HasPrefix(a, "{") {
				if _, rest, ok := strings.Cut(a, "}"); ok {
					a = rest
				}
			}
			if path, ok := strings.CutPrefix(a, "unix:"); ok {
				return path
			}
			if strings.HasPrefix(a, "/") {
				return a
			}
		}
		return ""
	}
	if dir := os.Getenv("PULSE_RUNTIME_PATH"); dir != "" {
		return filepath.Join(dir, "native")
	}
	if dir := os.Getenv("XDG_RUNTIME_DIR"); dir != "" {
		return filepath.Join(dir, "pulse", "native")
	}
	return ""
}

// cookie is the secret that clients of a server share, or nil.
func cookie() []byte {
	paths := []string{os.Getenv("PULSE_COOKIE")}
	if dir, err := os.UserConfigDir(); err == nil {
		paths = append(paths, filepath.Join(dir, "pulse", "cookie"))
	}
	for _, path := range paths {
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		b := make([]byte, 256)
		_, err = io.ReadFull(f, b)
		f.Close()
		if err == nil {
			return b
		}
	}
	return nil
}
