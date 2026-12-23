//go:build windows || (darwin && !ios)

package speech_test

// These tests speak with the system's voice into nothing: the output is silent.

import (
	"errors"
	"testing"
	"time"

	"recursiveai.org/go/oneplatform/speech"
)

func silent(t *testing.T) (*speech.Synth, chan speech.Event) {
	t.Helper()
	ch := make(chan speech.Event, 1024)
	s := speech.New(func(e speech.Event) { ch <- e }, speech.WithSilentOutput(true))
	t.Cleanup(func() { s.Close() })
	voices, err := s.Voices(t.Context())
	if errors.Is(err, speech.ErrUnavailable) || err == nil && len(voices) == 0 {
		t.Skip("no voices: ", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d voices, the first %+v", len(voices), voices[0])
	for _, v := range voices {
		if v.Default {
			t.Logf("default %+v", v)
		}
	}
	return s, ch
}

// until returns the events up to the one that ends an utterance.
func until(t *testing.T, ch chan speech.Event, last speech.Type) (events []speech.Event) {
	t.Helper()
	for {
		select {
		case e := <-ch:
			t.Logf("%d %v %d+%d %s %v", e.Utterance, e.Type, e.CharIndex, e.CharLength, e.Code, e.Elapsed)
			events = append(events, e)
			if e.Type == last || e.Type == speech.Error {
				return events
			}
		case <-time.After(30 * time.Second):
			t.Fatal("no event after", events)
		}
	}
}

func TestSystemSpeak(t *testing.T) {
	s, ch := silent(t)
	s.Speak(speech.Utterance{Text: "Hello brave new world", Lang: "en-US", Rate: 1.5, Pitch: 1.2, Volume: -1})
	events := until(t, ch, speech.End)
	var words [][2]int
	for _, e := range events {
		if e.Type == speech.Boundary {
			words = append(words, [2]int{e.CharIndex, e.CharLength})
		}
	}
	if events[0].Type != speech.Start || events[len(events)-1].Type != speech.End {
		t.Error("not from start to end", events)
	}
	if len(words) != 4 || words[1] != [2]int{6, 5} {
		t.Error("words", words)
	}
}

// With a silent output a system may synthesize faster than speech, so only the
// order of the events is checked.
func TestSystemPauseCancel(t *testing.T) {
	s, ch := silent(t)
	long := ""
	for range 60 {
		long += "the quick brown fox jumps over the lazy dog, "
	}
	s.Speak(speech.Utterance{Text: long, Rate: 0.5})
	s.Speak(speech.Utterance{Text: "queued"})
	until(t, ch, speech.Start)
	s.Pause()
	time.Sleep(300 * time.Millisecond)
	s.Resume()
	s.Cancel()
	var ended []speech.ErrorCode
	for len(ended) < 2 {
		events := until(t, ch, speech.End)
		e := events[len(events)-1]
		ended = append(ended, e.Code)
	}
	if ended[1] != speech.Canceled {
		t.Error("the queued utterance", ended)
	}
	s.Speak(speech.Utterance{Text: "again"})
	events := until(t, ch, speech.End)
	if events[len(events)-1].Type != speech.End {
		t.Error("speaking after a cancel", events)
	}
}
