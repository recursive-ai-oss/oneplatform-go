package speech

// SAPI 5. One goroutine, locked to its thread, owns the voice; while it speaks
// it asks for the voice's events every few milliseconds.

import (
	"context"
	"errors"
	"fmt"
	"math"
	"runtime"
	"strings"
	"time"

	win "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

const sapiPrefix = "sapi:"

type sapi struct {
	silent bool
	calls  chan func()
	out    chan note
	ended  chan struct{}

	// Owned by the engine's goroutine.
	v        *win.Voice
	id       int // of the utterance being spoken, 0 for none
	stream   uint32
	paused   bool
	stopping bool
}

var openEngine = func(silent bool) (engine, error) {
	e := &sapi{silent: silent, calls: make(chan func()), out: make(chan note, 4096), ended: make(chan struct{})}
	opened := make(chan error, 1)
	go e.run(opened)
	if err := <-opened; err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return e, nil
}

func (e *sapi) run(opened chan<- error) {
	// The thread ends with the goroutine, and its apartment with it.
	runtime.LockOSThread()
	defer close(e.ended)
	if hr := win.CoInitialize(true); !hr.Failed() {
		defer win.CoUninitialize()
	}
	v, err := win.NewVoice()
	opened <- err
	if err != nil {
		return
	}
	e.v = v
	defer v.Close()
	tick := time.NewTicker(15 * time.Millisecond)
	tick.Stop()
	for !e.stopping {
		var poll <-chan time.Time
		if e.id != 0 && !e.paused {
			tick.Reset(15 * time.Millisecond)
			poll = tick.C
		} else {
			tick.Stop()
		}
		select {
		case call := <-e.calls:
			call()
		case <-poll:
			e.collect()
		}
	}
}

// collect passes on the events of the utterance being spoken.
func (e *sapi) collect() {
	for _, ev := range e.v.Events() {
		if e.id == 0 || ev.Stream != e.stream {
			continue
		}
		switch ev.Kind {
		case win.SpeechStarted:
			e.send(note{id: e.id, t: Start})
		case win.SpeechWord:
			e.send(note{id: e.id, t: Boundary, index: ev.Index, length: ev.Length})
		case win.SpeechEnded:
			e.send(note{id: e.id, t: End})
			e.id = 0
		}
	}
}

// send never waits: the reader may be waiting for this goroutine.
func (e *sapi) send(n note) {
	if n.t == Boundary && len(e.out) > cap(e.out)/2 {
		return
	}
	select {
	case e.out <- n:
	default:
	}
}

// do runs f on the engine's goroutine and waits for it.
func (e *sapi) do(f func()) bool {
	done := make(chan struct{})
	select {
	case e.calls <- func() { defer close(done); f() }:
		<-done
		return true
	case <-e.ended:
		return false
	}
}

// rateSteps maps the web's rate onto SAPI's -10 to 10, where ten steps are
// three times as fast or as slow.
func rateSteps(rate float64) int { return int(math.Round(math.Log(rate) / math.Log(3) * 10)) }

// voiceFor picks the voice named, else the default one if it speaks lang, else
// the first that does. "" keeps the default.
func voiceFor(voices []win.SpeechVoice, defaultID, name, lang string) string {
	if id := strings.TrimPrefix(name, sapiPrefix); name != "" {
		for _, v := range voices {
			if v.ID == id {
				return id
			}
		}
	}
	if lang == "" {
		return ""
	}
	primary, _, _ := strings.Cut(lang, "-")
	best, score := "", 0
	for _, v := range voices {
		s := 0
		other, _, _ := strings.Cut(v.Language, "-")
		switch {
		case strings.EqualFold(v.Language, lang):
			s = 4
		case strings.EqualFold(other, primary):
			s = 2
		default:
			continue
		}
		if v.ID == defaultID {
			s++
		}
		if s > score {
			best, score = v.ID, s
		}
	}
	return best
}

func (e *sapi) speak(id int, u Utterance) (code ErrorCode) {
	rate, _, volume := u.Settings()
	if !e.do(func() {
		e.stop()
		if e.silent {
			if err := e.v.Silence(); err != nil {
				code = SynthesisFailed
				return
			}
		}
		voices, defaultID, _ := e.v.Voices()
		e.v.SetVoice(voiceFor(voices, defaultID, u.Voice, u.Lang))
		e.v.SetRate(rateSteps(rate))
		e.v.SetVolume(int(math.Round(volume * 100)))
		stream, err := e.v.Speak(u.Text)
		switch {
		case err == nil:
			e.id, e.stream = id, stream
		case !e.silent && !win.HasAudioOutput():
			code = AudioHardware
		default:
			code = SynthesisFailed
		}
	}) {
		return SynthesisUnavailable
	}
	return code
}

// stop ends the utterance being spoken without an event.
func (e *sapi) stop() {
	if e.id != 0 {
		e.v.Purge()
		e.id = 0
	}
	if e.paused {
		e.v.Resume()
		e.paused = false
	}
}

func (e *sapi) cancel() { e.do(e.stop) }

func (e *sapi) pause() {
	e.do(func() {
		if e.id != 0 && !e.paused {
			e.collect()
			e.v.Pause()
			e.paused = true
			e.send(note{id: e.id, t: Pause})
		}
	})
}

func (e *sapi) resume() {
	e.do(func() {
		if e.paused {
			e.v.Resume()
			e.paused = false
			e.send(note{id: e.id, t: Resume})
		}
	})
}

func (e *sapi) voices(ctx context.Context) (out []Voice, err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !e.do(func() {
		var voices []win.SpeechVoice
		var defaultID string
		voices, defaultID, err = e.v.Voices()
		for _, v := range voices {
			out = append(out, Voice{URI: sapiPrefix + v.ID, Name: v.Name, Lang: v.Language, Default: v.ID == defaultID, Local: true})
		}
	}) {
		return nil, ErrUnavailable
	}
	if err != nil {
		err = errors.Join(ErrUnavailable, err)
	}
	return out, err
}

// capabilities: SAPI takes pitch only as markup in the text, which would move
// the positions it reports.
func (e *sapi) capabilities() Capabilities {
	return Capabilities{Boundary: true, Pause: true, Volume: true}
}

func (e *sapi) notes() <-chan note { return e.out }

func (e *sapi) close() {
	e.do(func() { e.stopping = true })
	<-e.ended
}
