//go:build linux

package wl

import (
	"slices"
	"testing"
)

func TestTextInputDone(t *testing.T) {
	var got []string
	var queued []func()
	w := &Window{}
	w.handler = func(e Event) {
		switch e := e.(type) {
		case CompositionEvent:
			got = append(got, "composition:"+e.Text)
		case TextEvent:
			got = append(got, "text:"+e.Text)
		}
	}
	ti := &textInput{want: w, win: w, roundtrip: func(fn func()) { queued = append(queued, fn) }}
	preedit := func(s string) { ti.preedit, ti.hasPreedit = s, true; ti.done() }
	answer := func() {
		for _, fn := range queued {
			fn()
		}
		queued = nil
	}
	expect := func(name string, want ...string) {
		t.Helper()
		if !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
		got = nil
	}

	// The same pre-edit sent again is delivered once.
	preedit("ni")
	preedit("ni")
	expect("repeat", "composition:ni")

	// A done without preedit_string ends the composition once the
	// compositor has nothing more to say.
	ti.done()
	expect("before the answer")
	answer()
	expect("cancel", "composition:")

	// When the commit follows in a done of its own, the end and the text
	// arrive together.
	preedit("ni")
	ti.done()
	ti.commit, ti.hasCommit = "\u4f60", true
	ti.done()
	answer()
	expect("split commit", "composition:ni", "composition:", "text:\u4f60")
}
