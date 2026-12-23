package speech

import (
	"bufio"
	"errors"
	"fmt"
	"math"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// server answers as Speech Dispatcher does for one client, speaking each
// message at once.
func server(t *testing.T) string {
	path := filepath.Join(t.TempDir(), "s")
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		sc := bufio.NewScanner(c)
		data, id := false, 0
		for sc.Scan() {
			line := sc.Text()
			switch {
			case data && line == ".":
				data = false
				id++
				fmt.Fprintf(c, "225-%d\r\n225 OK MESSAGE QUEUED\r\n", id)
				for _, ev := range []string{"701", "700", "702"} {
					mark := ""
					if ev == "700" {
						mark = "700-1\r\n"
					}
					fmt.Fprintf(c, "%s-%d\r\n%s-9\r\n%s%s END\r\n", ev, id, ev, mark, ev)
				}
			case data:
			case line == "SPEAK":
				data = true
				fmt.Fprint(c, "230 OK RECEIVING DATA\r\n")
			case strings.HasPrefix(line, "LIST"):
				fmt.Fprint(c, "249-english\ten-US\tnone\r\n249 OK VOICE LIST SENT\r\n")
			default:
				fmt.Fprint(c, "208 OK\r\n")
			}
		}
	}()
	return "unix_socket:" + path
}

func next(t *testing.T, ch chan Event) Event {
	select {
	case e := <-ch:
		return e
	case <-time.After(5 * time.Second):
		t.Fatal("no event")
		return Event{}
	}
}

func TestSpeak(t *testing.T) {
	ch := make(chan Event, 16)
	s := New(func(e Event) { ch <- e }, WithAddress(server(t)))
	defer s.Close()
	s.Speak(Utterance{Text: "Hello brave"})
	for _, want := range []Type{Start, Boundary, End} {
		e := next(t, ch)
		if e.Type != want || want == Boundary && (e.CharIndex != 6 || e.CharLength != 5) {
			t.Fatalf("event %+v, want %v", e, want)
		}
	}
	v, err := s.Voices(t.Context())
	if err != nil || len(v) != 1 || v[0].Lang != "en-US" {
		t.Fatalf("voices %v, %v", v, err)
	}
}

func TestNoServiceAndCancel(t *testing.T) {
	ch := make(chan Event, 16)
	s := New(func(e Event) { ch <- e }, WithAddress("unix_socket:/nonexistent/speechd.sock"))
	defer s.Close()
	s.Speak(Utterance{Text: "x"})
	if e := next(t, ch); e.Type != Error || e.Code != SynthesisUnavailable {
		t.Fatalf("event %+v", e)
	}
	s.Pause()
	s.Speak(Utterance{Text: "x"})
	s.Cancel()
	if e := next(t, ch); e.Code != Canceled || e.Utterance != 2 || s.Pending() {
		t.Fatalf("event %+v", e)
	}
}

func FuzzReadReply(f *testing.F) {
	f.Add("225-1\r\n225 OK\r\n")
	f.Add("7")
	f.Fuzz(func(t *testing.T, s string) {
		r := bufio.NewReaderSize(strings.NewReader(s), maxLine)
		for {
			rep, err := readReply(r)
			if err != nil {
				return
			}
			if len(rep.data) > maxLines {
				t.Fatal("too many lines")
			}
		}
	})
}

func ExampleNew() {
	done := make(chan Event)
	s := New(func(e Event) { done <- e }, WithAddress("unix_socket:/nonexistent/speechd.sock"))
	defer s.Close()
	s.Speak(Utterance{Text: "Hello"})
	e := <-done
	fmt.Println(e.Type, e.Code)
	// Output: error synthesis-unavailable
}

func BenchmarkSSML(b *testing.B) {
	text := strings.Repeat("a few words <here> ", 100)
	b.ReportAllocs()
	for b.Loop() {
		if _, words := ssml(text); len(words) != 400 {
			b.Fatal(len(words))
		}
	}
}

// A voice list as long as eSpeak NG's is one reply.
func TestLongReply(t *testing.T) {
	s := strings.Repeat("249-English+Adam\ten\tAdam\r\n", 15000) + "249 OK VOICE LIST SENT\r\n"
	r, err := readReply(bufio.NewReaderSize(strings.NewReader(s), maxLine))
	if err != nil || len(r.data) != 15000 {
		t.Fatalf("%d lines, %v", len(r.data), err)
	}
}

func TestSettings(t *testing.T) {
	for _, c := range []struct {
		u                   Utterance
		rate, pitch, volume float64
	}{
		{Utterance{}, 1, 1, 1},
		{Utterance{Rate: 100, Pitch: 5, Volume: 7}, 10, 2, 1},
		{Utterance{Rate: 0.01, Pitch: -1, Volume: -1}, 0.1, 0, 0},
		{Utterance{Rate: math.NaN(), Pitch: math.NaN(), Volume: math.NaN()}, 1, 1, 1},
		{Utterance{Rate: math.Inf(1), Pitch: math.Inf(-1), Volume: 0.25}, 10, 0, 0.25},
		{Utterance{Volume: 0.5, Mute: true}, 1, 1, 0},
	} {
		if r, p, v := c.u.Settings(); r != c.rate || p != c.pitch || v != c.volume {
			t.Errorf("%+v: %v %v %v", c.u, r, p, v)
		}
	}
}

func TestCapabilities(t *testing.T) {
	s := New(nil, WithAddress(server(t)))
	defer s.Close()
	if c, err := s.Capabilities(t.Context()); err != nil || !c.Boundary || !c.Pause || !c.Pitch || !c.Volume {
		t.Fatal(c, err)
	}
	none := New(nil, WithAddress("unix_socket:/nonexistent/speechd.sock"))
	defer none.Close()
	if c, err := none.Capabilities(t.Context()); !errors.Is(err, ErrUnavailable) || c != (Capabilities{}) {
		t.Fatal(c, err)
	}
}

// The rates the cases of the Web Speech API's range come to on SSIP's scale.
func TestSSIPRate(t *testing.T) {
	for rate, want := range map[float64]string{0.1: "-100", 0.55: "-50", 1: "0", 5.5: "50", 10: "100"} {
		if got := scale(ssipRate(rate)); got != want {
			t.Error(rate, got, want)
		}
	}
}
