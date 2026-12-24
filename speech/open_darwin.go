//go:build darwin && !ios && (amd64 || arm64)

package speech

// AVSpeechSynthesizer
// (https://developer.apple.com/documentation/avfaudio/avspeechsynthesizer).
// It and its delegate belong to the main thread.

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	macwin "recursiveai.org/go/oneplatform/internal/darwin"
	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
)

const avPrefix = "av:"

// mainWait is how long a call waits for the main thread's run loop.
const mainWait = 5 * time.Second

type avspeech struct {
	silent bool
	out    chan note

	// Main thread only.
	synth     ns.ID
	utterance ns.ID
	id        int
	paused    bool
}

// The one delegate and the utterances it speaks of. Main thread only.
var (
	delegate ns.ID
	speaking = map[ns.ID]*avspeech{}
)

var openEngine = func(silent bool) (engine, error) {
	if err := ns.LoadFramework("AVFoundation"); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return &avspeech{silent: silent, out: make(chan note, 4096)}, nil
}

// send never waits: the delegate runs on the main thread.
func (e *avspeech) send(n note) {
	if n.t == Boundary && len(e.out) > cap(e.out)/2 {
		return
	}
	select {
	case e.out <- n:
	default:
	}
}

// report passes on an event of an utterance that is still ours.
func report(utterance ns.ID, n note, last bool) {
	e := speaking[utterance]
	if e == nil || e.utterance != utterance {
		return
	}
	n.id = e.id
	e.send(n)
	if last {
		e.forget()
	}
}

func (e *avspeech) forget() {
	if e.utterance != 0 {
		delete(speaking, e.utterance)
		ns.Release(e.utterance)
		e.utterance, e.id = 0, 0
	}
}

func makeDelegate() error {
	if delegate != 0 {
		return nil
	}
	// Each method gets the synthesizer first and the utterance last.
	simple := func(t Type, code ErrorCode, last bool) func(*ns.Call) {
		return func(c *ns.Call) { report(c.Int(1), note{t: t, code: code}, last) }
	}
	method := func(name string, do func(*ns.Call)) ns.Method {
		return ns.Method{Sel: "speechSynthesizer:" + name, Types: "v@:@@", Do: do}
	}
	_, err := ns.NewClass("OnePlatformSpeechDelegate", "NSObject", []string{"AVSpeechSynthesizerDelegate"}, []ns.Method{
		method("didStartSpeechUtterance:", simple(Start, "", false)),
		method("didFinishSpeechUtterance:", simple(End, "", true)),
		method("didPauseSpeechUtterance:", simple(Pause, "", false)),
		method("didContinueSpeechUtterance:", simple(Resume, "", false)),
		// Cancel lets go of an utterance first, so this one was stopped from
		// outside.
		method("didCancelSpeechUtterance:", simple(Error, Interrupted, true)),
		{Sel: "speechSynthesizer:willSpeakRangeOfSpeechString:utterance:", Types: "v@:@{_NSRange=QQ}@", Do: func(c *ns.Call) {
			// The NSRange takes two argument registers, in UTF-16 units.
			location, length := c.Int(1), c.Int(2)
			if location < 1<<30 && length < 1<<30 {
				report(c.Int(3), note{t: Boundary, index: int(location), length: int(length)}, false)
			}
		}},
	})
	if err != nil {
		return err
	}
	delegate = ns.New("OnePlatformSpeechDelegate")
	if delegate == 0 {
		return errors.New("speech: no delegate")
	}
	return nil
}

func onMain(f func()) error {
	ctx, cancel := context.WithTimeout(context.Background(), mainWait)
	defer cancel()
	return macwin.OnMain(ctx, f)
}

// float32Arg is a float parameter: the low half of its register.
func float32Arg(v float64) float64 { return math.Float64frombits(uint64(math.Float32bits(float32(v)))) }

func avVoice(name, lang string) ns.ID {
	class := ns.Class("AVSpeechSynthesisVoice")
	if id := strings.TrimPrefix(name, avPrefix); name != "" {
		if v := ns.Send(class, "voiceWithIdentifier:", ns.String(id)); v != 0 {
			return v
		}
	}
	if lang == "" {
		return 0
	}
	return ns.Send(class, "voiceWithLanguage:", ns.String(lang))
}

func (e *avspeech) speak(id int, u Utterance) (code ErrorCode) {
	rate, pitch, volume := u.Settings()
	if e.silent {
		volume = 0
	}
	err := onMain(func() {
		e.stop()
		if makeDelegate() != nil {
			code = SynthesisUnavailable
			return
		}
		if e.synth == 0 {
			if e.synth = ns.New("AVSpeechSynthesizer"); e.synth == 0 {
				code = SynthesisUnavailable
				return
			}
			ns.Send(e.synth, "setDelegate:", delegate)
		}
		utterance := ns.Send(ns.Class("AVSpeechUtterance"), "speechUtteranceWithString:", ns.String(u.Text))
		if utterance == 0 {
			code = SynthesisFailed
			return
		}
		// AVFoundation's rates run from 0 to 1 with 0.5 the default, and its
		// pitch from 0.5 to 2.
		ns.SendF(utterance, "setRate:", nil, float32Arg(0.5+0.5*math.Log10(rate)))
		ns.SendF(utterance, "setPitchMultiplier:", nil, float32Arg(min(max(pitch, 0.5), 2)))
		ns.SendF(utterance, "setVolume:", nil, float32Arg(volume))
		if v := avVoice(u.Voice, u.Lang); v != 0 {
			ns.Send(utterance, "setVoice:", v)
		}
		e.utterance, e.id = ns.Retain(utterance), id
		speaking[e.utterance] = e
		ns.Send(e.synth, "speakUtterance:", utterance)
	})
	if err != nil {
		return SynthesisUnavailable
	}
	return code
}

// stop ends what is being spoken without an event, and lets the synthesizer go
// with it: one stopped while paused, or before it has acted on
// continueSpeaking (which only its delegate later confirms), may stay paused
// and never report the end of the next utterance. The next speak makes a new
// one.
func (e *avspeech) stop() {
	if e.utterance == 0 && !e.paused {
		return
	}
	e.forget()
	e.drop()
	e.paused = false
}

// drop stops and releases the synthesizer.
func (e *avspeech) drop() {
	if e.synth == 0 {
		return
	}
	ns.Send(e.synth, "setDelegate:", 0)
	ns.Send(e.synth, "stopSpeakingAtBoundary:", 0) // immediately
	ns.Release(e.synth)
	e.synth = 0
}

func (e *avspeech) cancel() { _ = onMain(e.stop) }

func (e *avspeech) pause() {
	_ = onMain(func() {
		if e.utterance != 0 {
			e.paused = true
			ns.Send(e.synth, "pauseSpeakingAtBoundary:", 0)
		}
	})
}

func (e *avspeech) resume() {
	_ = onMain(func() {
		if e.paused {
			e.paused = false
			ns.Send(e.synth, "continueSpeaking")
		}
	})
}

// maxVoices bounds the voices listed.
const maxVoices = 4096

// voices asks a class, which any thread may.
func (e *avspeech) voices(ctx context.Context) (out []Voice, err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ns.Pool(func() {
		class := ns.Class("AVSpeechSynthesisVoice")
		text := func(obj ns.ID, selector string) string {
			s, _ := ns.GoString(ns.Send(obj, selector), 1024)
			return s
		}
		var standard string
		if v := ns.Send(class, "voiceWithLanguage:", ns.Send(class, "currentLanguageCode")); v != 0 {
			standard = text(v, "identifier")
		}
		list := ns.Send(class, "speechVoices")
		for i := range min(ns.Send(list, "count"), maxVoices) {
			v := ns.Send(list, "objectAtIndex:", i)
			id := text(v, "identifier")
			out = append(out, Voice{URI: avPrefix + id, Name: text(v, "name"), Lang: text(v, "language"),
				Default: id == standard, Local: true})
		}
	})
	return out, nil
}

func (e *avspeech) capabilities() Capabilities {
	return Capabilities{Boundary: true, Pause: true, Pitch: true, Volume: true}
}

func (e *avspeech) notes() <-chan note { return e.out }

// close does not wait: the main thread may be the one closing.
func (e *avspeech) close() {
	go onMain(func() {
		e.stop()
		e.drop() // one that is idle stays after stop
	})
}
