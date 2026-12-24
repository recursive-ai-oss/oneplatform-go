//go:build darwin && !ios && (amd64 || arm64)

package speech

import (
	"slices"
	"testing"

	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
)

// What the stand-in was told, on the main thread only. It is not the test's own
// variable because a class, and so its methods, is registered once per process.
var standInTold []string

// A stand-in synthesizer that only records what it is told, so nothing is
// spoken: a cancel right after a resume must not leave it for the next
// utterance, since it may not have continued yet.
func TestCancelDropsTheSynthesizer(t *testing.T) {
	if err := ns.Load(); err != nil {
		t.Skip(err)
	}
	method := func(sel, types string) ns.Method {
		return ns.Method{Sel: sel, Types: types, Do: func(*ns.Call) { standInTold = append(standInTold, sel) }}
	}
	var err error
	var e *avspeech
	run := func(f func()) {
		if err := onMain(f); err != nil {
			t.Fatal(err)
		}
	}
	run(func() {
		standInTold = nil
		_, err = ns.NewClass("OnePlatformSpeechStandIn", "NSObject", nil, []ns.Method{
			method("pauseSpeakingAtBoundary:", "B@:q"),
			method("continueSpeaking", "B@:"),
			method("stopSpeakingAtBoundary:", "B@:q"),
			method("setDelegate:", "v@:@"),
		})
		if err != nil {
			return
		}
		e = &avspeech{out: make(chan note, 1), synth: ns.New("OnePlatformSpeechStandIn"), utterance: ns.New("NSObject"), id: 1}
		speaking[e.utterance] = e
	})
	if err != nil {
		t.Fatal(err)
	}
	e.pause()
	e.resume()
	e.cancel()
	run(func() {
		if e.synth != 0 || e.utterance != 0 {
			t.Error("the synthesizer or the utterance is kept")
		}
		want := []string{"pauseSpeakingAtBoundary:", "continueSpeaking", "setDelegate:", "stopSpeakingAtBoundary:"}
		if !slices.Equal(standInTold, want) {
			t.Errorf("told %v, want %v", standInTold, want)
		}
	})
}
