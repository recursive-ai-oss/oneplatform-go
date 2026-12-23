# Sound and media files

Package `media` decodes files; package `audio` plays samples. Neither keeps a clock or draws: you decide when to read and where the result goes.

```go
package main

import (
	"context"
	"errors"
	"io"
	"log"
	"os"

	"recursiveai.org/go/oneplatform/audio"
	"recursiveai.org/go/oneplatform/media"
)

func play(name string) error {
	r, err := media.Open(name)
	if err != nil {
		return err
	}
	defer r.Close()
	track := r.Info().Audio
	if track == nil {
		return errors.New("no sound in this file")
	}
	s, err := audio.Open(audio.Format{Rate: track.SampleRate, Channels: track.Channels})
	if err != nil {
		return err
	}
	defer s.Close()
	for {
		b, err := r.ReadAudio()
		if errors.Is(err, io.EOF) {
			return s.Drain(context.Background())
		}
		if err != nil {
			return err
		}
		if _, err := s.Write(b.Samples); err != nil {
			return err
		}
	}
}

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: play file")
	}
	if err := play(os.Args[1]); err != nil {
		log.Fatal(err)
	}
}
```

## Playing

`Write` waits while the queue is full, so play from a goroutine of its own. `Pause`, `Resume`, `Flush`, `SetVolume` and `SetMuted` work while it writes. `Position` is what the listener hears now: show pictures by it.

Linux uses the PulseAudio protocol (PulseAudio or PipeWire), Windows WASAPI, macOS an Audio Queue. A web page and other systems answer `audio.ErrUnsupported`. There is no recording (microphone) API.

## Decoding

`ReadFrame` gives the next picture as BGRA pixels, which you can hand to `Window.Present` at the same size. `Seek` moves both sound and pictures. `CanPlayType` answers like HTML's `canPlayType`.

| | Windows, macOS | Linux | Browser |
|---|---|---|---|
| WAVE, AIFF, CAF | yes | yes | yes |
| MP3, AAC, FLAC, Opus, Vorbis | what the system decodes | decoded in Go | no |
| Pictures (H.264, H.265, ...) | what the system decodes | not yet | no |

The Linux video element shows no picture yet.

A codec the system lacks is `*media.CodecError`.
