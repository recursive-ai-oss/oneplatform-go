package speech

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
)

type fakeEngine struct {
	ch    chan note
	fail  ErrorCode
	mu    sync.Mutex
	calls []string
}

func (f *fakeEngine) log(s string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, s)
}

func (f *fakeEngine) speak(id int, u Utterance) ErrorCode {
	if f.fail != "" {
		return f.fail
	}
	f.log("speak " + u.Text)
	f.ch <- note{id: id, t: Start}
	f.ch <- note{id: id, t: Boundary, index: 0, length: 3}
	if u.Text != "long" {
		f.ch <- note{id: id, t: End}
	}
	return ""
}
func (f *fakeEngine) pause()  { f.log("pause") }
func (f *fakeEngine) resume() { f.log("resume") }
func (f *fakeEngine) cancel() { f.log("cancel") }
func (f *fakeEngine) voices(context.Context) ([]Voice, error) {
	return []Voice{{Name: "a"}}, nil
}
func (f *fakeEngine) capabilities() Capabilities { return Capabilities{Pause: true} }
func (f *fakeEngine) notes() <-chan note         { return f.ch }
func (f *fakeEngine) close()                     { f.log("close") }

func TestEngine(t *testing.T) {
	fake := &fakeEngine{ch: make(chan note, 16)}
	ch := make(chan Event, 16)
	s := New(func(e Event) { ch <- e })
	s.open = func(bool) (engine, error) { return fake, nil }
	expect := func(utterance int, typ Type, code ErrorCode) {
		t.Helper()
		if e := next(t, ch); e.Utterance != utterance || e.Type != typ || e.Code != code {
			t.Fatalf("event %+v, want %d %v %q", e, utterance, typ, code)
		}
	}
	s.Speak(Utterance{Text: "one"})
	expect(1, Start, "")
	expect(1, Boundary, "")
	expect(1, End, "")
	s.Speak(Utterance{Text: "long"})
	expect(2, Start, "")
	expect(2, Boundary, "")
	s.Pause()
	s.Resume()
	s.Cancel()
	expect(2, Error, Canceled)
	if v, err := s.Voices(t.Context()); err != nil || len(v) != 1 {
		t.Fatal(v, err)
	}
	if c, err := s.Capabilities(t.Context()); err != nil || !c.Pause || c.Pitch {
		t.Fatal(c, err)
	}
	s.Close()
	if want := []string{"speak one", "speak long", "pause", "resume", "cancel", "close"}; !slices.Equal(fake.calls, want) {
		t.Error(fake.calls)
	}
	if _, err := s.Voices(t.Context()); !errors.Is(err, ErrUnavailable) {
		t.Error("voices after Close", err)
	}
}

func TestEngineFails(t *testing.T) {
	ch := make(chan Event, 16)
	s := New(func(e Event) { ch <- e })
	defer s.Close()
	s.open = func(bool) (engine, error) { return &fakeEngine{fail: AudioHardware}, nil }
	s.Speak(Utterance{Text: "x"})
	if e := next(t, ch); e.Type != Error || e.Code != AudioHardware {
		t.Fatalf("%+v", e)
	}
}
