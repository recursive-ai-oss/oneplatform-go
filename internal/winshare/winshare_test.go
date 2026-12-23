package winshare

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

// The identifier of TypedEventHandler<ToastNotification, Object>, as the
// Windows SDK header windows.ui.notifications.h declares it.
func TestParameterizedIID(t *testing.T) {
	got := ParameterizedIID("pinterface({9de1c534-6ae1-11e0-84e1-18a905bcc53f};" +
		"rc(Windows.UI.Notifications.ToastNotification;{997e2675-059e-4e60-8b06-1760917c8b80});cinterface(IInspectable))")
	want := GUID{0xAB54DE2D, 0x97D9, 0x5528, [8]byte{0xB6, 0xAD, 0x10, 0x5A, 0xFE, 0x15, 0x65, 0x30}}
	if got != want {
		t.Errorf("%+x, want %+x", got, want)
	}
}

func TestFileNames(t *testing.T) {
	got := FileNames([]string{`a\b/notes.txt`, "notes.txt", "Notes.TXT", "con.log", "..", "q?:*.md ", "com1"})
	want := []string{"notes.txt", "notes (2).txt", "Notes (3).TXT", "_con.log", "file", "q___.md", "_com1"}
	if !slices.Equal(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
	if n := FileNames([]string{strings.Repeat("é", 400) + ".txt"})[0]; len(n) > maxName || !strings.HasSuffix(n, "é.txt") {
		t.Errorf("long name: %d bytes", len(n))
	}
}

// The identifiers windows.applicationmodel.datatransfer.h declares for the
// handlers of the share interface's events.
func TestHandlerIdentifiers(t *testing.T) {
	for _, c := range []struct {
		signature string
		want      GUID
	}{
		{SigRequested, GUID{0xec6f9cc8, 0x46d0, 0x5e0e, [8]byte{0xb4, 0xd2, 0x7d, 0x77, 0x73, 0xae, 0x37, 0xa0}}},
		{SigChosen, GUID{0xc4ac1ba2, 0x7851, 0x5a44, [8]byte{0xbc, 0x8d, 0x3d, 0x7c, 0x71, 0x3f, 0x1f, 0x41}}},
		{SigCompleted, GUID{0xf8f7e24a, 0x56fe, 0x58df, [8]byte{0xbc, 0x15, 0x23, 0x65, 0xae, 0xc0, 0x39, 0x66}}},
		{SigCanceled, GUID{0xc156b0c3, 0x1cbc, 0x5ca4, [8]byte{0x90, 0x1c, 0x62, 0xc5, 0xa8, 0xca, 0x5c, 0xb5}}},
	} {
		if got := ParameterizedIID(c.signature); got != c.want {
			t.Errorf("%s: %+x, want %+x", c.signature, got, c.want)
		}
	}
}

const (
	app, other, sheet, desk = 1, 2, 3, 4
)

func TestWatch(t *testing.T) {
	type step struct {
		s     float64
		front uintptr
		shown bool // the sheet is still on screen
		want  Outcome
	}
	for name, c := range map[string]struct {
		before uintptr
		steps  []step
	}{
		"back in the program": {app, []step{
			{1, app, false, Open}, {2, sheet, true, Open}, {60, sheet, true, Open},
			{61, app, true, Open}, {62.9, app, true, Open}, {63, app, true, Dismissed}}},
		"gone, with another window in front": {app, []step{
			{1, sheet, true, Open}, {1.5, sheet, true, Open},
			{3, desk, false, Open}, {5, desk, false, Dismissed}}},
		"gone, with nothing in front": {app, []step{
			{1, sheet, true, Open}, {1.5, sheet, true, Open},
			{3, 0, false, Open}, {5, 0, false, Dismissed}}},
		"left open behind another window": {app, []step{
			{1, sheet, true, Open}, {1.5, sheet, true, Open},
			{3, desk, true, Open}, {600, desk, true, Open}}},
		"something passing by is not the interface": {app, []step{
			{1, sheet, false, Open}, {1.1, desk, false, Open}, {1.7, desk, false, Open}, {60, desk, false, Open}}},
		"back and away again": {app, []step{
			{1, sheet, true, Open}, {2, app, true, Open}, {3, sheet, true, Open},
			{4, app, true, Open}, {5.5, app, true, Open}}},
		"never appeared":                 {app, []step{{9, app, false, Open}, {10, app, false, Missing}}},
		"never appeared over another":    {other, []step{{1, other, false, Open}, {10, other, false, Missing}}},
		"never appeared, user came back": {other, []step{{1, app, false, Open}, {10, app, false, Missing}}},
	} {
		shown := false
		w := NewWatch(at(0), c.before, func(h uintptr) bool { return h != sheet || shown })
		for _, s := range c.steps {
			shown = s.shown
			if got := w.Step(at(s.s), Desktop{Front: s.front, Ours: s.front == app}); got != s.want {
				t.Errorf("%s at %v: %v, want %v", name, s.s, got, s.want)
			}
		}
	}
}

func at(s float64) time.Time { return time.Unix(0, 0).Add(time.Duration(s * float64(time.Second))) }

func TestWait(t *testing.T) {
	boom := errors.New("boom")
	for name, c := range map[string]struct {
		chosen, canceled, done bool
		filled                 error
		ticks                  []float64
		want                   Outcome
		err                    error
	}{
		"chosen":                  {chosen: true, want: Chosen},
		"canceled":                {canceled: true, want: Dismissed},
		"chosen wins over cancel": {chosen: true, canceled: true, want: Chosen},
		"chosen wins over ctx":    {chosen: true, done: true, want: Chosen},
		"chosen wins over error":  {chosen: true, filled: boom, want: Chosen},
		"context":                 {done: true, want: Open, err: context.Canceled},
		"not taken":               {filled: boom, want: Open, err: boom},
		"never appeared":          {ticks: []float64{10}, want: Missing},
	} {
		// Repeated, because which ready channel is read first is random.
		for range 50 {
			chosen, canceled := make(chan struct{}, 1), make(chan struct{}, 1)
			filled := make(chan error, 1)
			tick := make(chan time.Time, len(c.ticks))
			ctx, cancel := context.WithCancel(context.Background())
			if c.chosen {
				chosen <- struct{}{}
			}
			if c.canceled {
				canceled <- struct{}{}
			}
			if c.filled != nil {
				filled <- c.filled
			}
			if c.done {
				cancel()
			}
			for _, s := range c.ticks {
				tick <- at(s)
			}
			w := NewWatch(at(0), app, func(uintptr) bool { return true })
			got, err := w.Wait(ctx, Signals{chosen, canceled, filled}, tick, func() Desktop { return Desktop{Front: app, Ours: true} })
			cancel()
			if got != c.want || !errors.Is(err, c.err) {
				t.Fatalf("%s: %v, %v", name, got, err)
			}
		}
	}
}
