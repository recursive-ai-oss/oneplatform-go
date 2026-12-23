// Package speech speaks text with the system's text-to-speech service, with the
// model of the Web Speech API's speechSynthesis: utterances are spoken one
// after another and report start, word boundaries, pause, resume and then
// either end or one error.
//
//	s := speech.New(func(e speech.Event) { ... })
//	defer s.Close()
//	s.Speak(speech.Utterance{Text: "Hello, world", Lang: "en-US"})
//
// On Linux the service is Speech Dispatcher, spoken to over its socket with
// SSIP (the Speech Synthesis Interface Protocol); SPEECHD_ADDRESS names the
// socket as that protocol's clients read it. On Windows it is SAPI 5 and on
// macOS AVSpeechSynthesizer. Having no service is not an error: Voices is
// empty and each utterance ends with "synthesis-unavailable". Other systems
// report no service.
//
// macOS reports the events of an utterance on the main thread, so they arrive
// while the program's main run loop turns, as it does under a window system's
// event loop.
//
// With the environment variable ONEPLATFORM_SPEECH_TRACE set to 1, what
// Speech Dispatcher refuses is printed to standard error.
//
// With the environment variable ONEPLATFORM_SPEECH_NULL_OUTPUT set, or with
// [WithSilentOutput], nothing is played: Windows and macOS synthesize into
// memory and Speech Dispatcher is told the lowest volume.
//
// A Synth is safe for concurrent use; a program with a window hands what the
// handler learns to the window's goroutine with App.Post. The handler runs on
// the Synth's own goroutine, one event at a time and never inside the call that
// caused it; it may call Speak, Cancel, Pause and Resume, but not Voices or
// Close.
package speech

import (
	"recursiveai.org/go/oneplatform/internal/errs"

	"context"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf16"
)

// ErrUnavailable is matched by the errors for a missing or failing service.
var ErrUnavailable = errs.Unsupported("speech: no speech service")

// ErrorCode says why an utterance ended in an Error event.
type ErrorCode string

// The error codes: all those of the Web Speech API, spelled
// as it does. A service reports only the ones it can tell apart; Speech
// Dispatcher gives Canceled, Interrupted, SynthesisUnavailable,
// SynthesisFailed and TextTooLong; Windows also AudioHardware.
const (
	Canceled             ErrorCode = "canceled"
	Interrupted          ErrorCode = "interrupted" // another program stopped it
	AudioBusy            ErrorCode = "audio-busy"
	AudioHardware        ErrorCode = "audio-hardware"
	Network              ErrorCode = "network"
	SynthesisUnavailable ErrorCode = "synthesis-unavailable"
	SynthesisFailed      ErrorCode = "synthesis-failed"
	LanguageUnavailable  ErrorCode = "language-unavailable"
	VoiceUnavailable     ErrorCode = "voice-unavailable"
	TextTooLong          ErrorCode = "text-too-long"
	InvalidArgument      ErrorCode = "invalid-argument"
	NotAllowed           ErrorCode = "not-allowed"
)

const maxText = 32 << 10

// Type is what an event reports.
type Type uint8

// The event types.
const (
	Start Type = iota
	Boundary
	Pause
	Resume
	End
	Error
)

var typeNames = [...]string{"start", "boundary", "pause", "resume", "end", "error"}

// String returns the Web Speech name of the event.
func (t Type) String() string { return typeNames[t] }

// Event reports on one utterance.
type Event struct {
	// Utterance is the number Speak returned.
	Utterance int
	Type      Type
	// CharIndex and CharLength locate the word of a Boundary, in UTF-16 units
	// of the text.
	CharIndex, CharLength int
	// Elapsed is the time since the utterance started.
	Elapsed time.Duration
	// Code is why, in an Error event; empty otherwise.
	Code ErrorCode
}

// Utterance is text to speak. Zero fields mean the service's defaults. A
// number outside its range is held to the nearer end, see
// [Utterance.Settings].
type Utterance struct {
	// Text is what is spoken.
	Text string
	// Lang is a language tag such as "en-US", and Voice a Voice's URI.
	Lang, Voice string
	// Rate runs from 0.1 to 10 and Pitch from 0 to 2; zero means 1.
	Rate, Pitch float64
	// Volume runs from 0 to 1; zero means full. Mute speaks without sound.
	Volume float64
	Mute   bool
}

// Settings is the rate, pitch and volume the utterance is spoken with: rate
// from 0.1 to 10, pitch from 0 to 2 and volume from 0 to 1. Zero and NaN are
// the defaults, which are 1. A number outside its range is held to the nearer
// end, so a negative Pitch asks for the lowest pitch and a negative Volume for
// silence, as Mute does.
func (u Utterance) Settings() (rate, pitch, volume float64) {
	hold := func(v, low, high float64) float64 {
		if v == 0 || math.IsNaN(v) {
			return 1
		}
		return min(max(v, low), high)
	}
	rate, pitch, volume = hold(u.Rate, 0.1, 10), hold(u.Pitch, 0, 2), hold(u.Volume, 0, 1)
	if u.Mute {
		volume = 0
	}
	return rate, pitch, volume
}

// Capabilities is what a service does with an utterance. A setting it cannot
// honour is accepted and ignored.
type Capabilities struct {
	// Boundary is set when word boundaries are reported.
	Boundary bool
	// Pause is set when Pause holds a running utterance, not only the queue.
	Pause bool
	// Pitch and Volume are set when those settings are honoured.
	Pitch, Volume bool
}

// Voice is one voice the service offers.
type Voice struct {
	// URI identifies the voice; Name is for people and Lang a language tag.
	URI, Name, Lang string
	Default, Local  bool
}

type job struct {
	id      int
	u       Utterance
	msg     string // the service's message id once queued
	started time.Time
	words   [][2]int
}

// Synth queues utterances and speaks them one after another.
type Synth struct {
	handler func(Event)
	address string
	wake    chan struct{}
	done    chan struct{}

	mu      sync.Mutex
	queue   []*job
	cur     *job
	out     []Event
	ops     []func()
	paused  bool
	closed  bool
	nextID  int
	conn    *conn // owned by the run goroutine
	backlog []reply

	silent       bool
	trace        bool                              // print what the service refuses
	open         func(silent bool) (engine, error) // nil for Speech Dispatcher
	engineMu     sync.Mutex
	engine       engine
	engineClosed bool
}

// Option configures New.
type Option func(*Synth)

// WithAddress names the service's socket as SPEECHD_ADDRESS does:
// "unix_socket:/path" or "inet_socket:host:port".
func WithAddress(address string) Option { return func(s *Synth) { s.address = address } }

// WithSilentOutput, when on, synthesizes without playing, so that events and
// timing happen and nothing is heard. Windows and macOS synthesize into
// memory; with Speech Dispatcher every utterance is spoken as with
// [Utterance.Mute]. The default is off, unless the environment variable
// ONEPLATFORM_SPEECH_NULL_OUTPUT is set.
func WithSilentOutput(on bool) Option { return func(s *Synth) { s.silent = on } }

// New returns a synthesizer. It connects when first needed. handler may be nil.
func New(handler func(Event), opts ...Option) *Synth {
	s := &Synth{handler: handler, wake: make(chan struct{}, 1), done: make(chan struct{}), open: openEngine,
		silent: os.Getenv("ONEPLATFORM_SPEECH_NULL_OUTPUT") != "",
		trace:  os.Getenv("ONEPLATFORM_SPEECH_TRACE") == "1"}
	for _, o := range opts {
		o(s)
	}
	go s.run()
	return s
}

func (s *Synth) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Speak queues an utterance behind the earlier ones and returns its number,
// counted from 1.
func (s *Synth) Speak(u Utterance) int {
	s.mu.Lock()
	s.nextID++
	j := &job{id: s.nextID, u: u}
	if !s.closed {
		s.queue = append(s.queue, j)
	}
	s.mu.Unlock()
	s.poke()
	return j.id
}

// Cancel stops the running utterance and empties the queue; each reports an
// Error event with "canceled".
func (s *Synth) Cancel() {
	s.mu.Lock()
	all := s.queue
	if s.cur != nil {
		all = append([]*job{s.cur}, all...)
		if s.cur.msg != "" {
			s.ops = append(s.ops, func() { s.control("CANCEL") })
		}
	}
	for _, j := range all {
		s.out = append(s.out, j.event(Error, Canceled))
	}
	s.queue, s.cur = nil, nil
	s.mu.Unlock()
	s.poke()
}

// Pause holds the running utterance and the queue until Resume.
func (s *Synth) Pause() { s.setPaused(true, "PAUSE") }

// Resume continues after Pause.
func (s *Synth) Resume() { s.setPaused(false, "RESUME") }

func (s *Synth) setPaused(p bool, command string) {
	s.mu.Lock()
	if s.paused != p {
		s.paused = p
		if s.cur != nil {
			s.ops = append(s.ops, func() { s.control(command) })
		}
	}
	s.mu.Unlock()
	s.poke()
}

// Speaking reports whether an utterance has started and not ended.
func (s *Synth) Speaking() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cur != nil && !s.cur.started.IsZero()
}

// Pending reports whether an utterance waits for its turn.
func (s *Synth) Pending() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.queue) > 0 || s.cur != nil && s.cur.started.IsZero()
}

// Paused reports whether Pause is in effect.
func (s *Synth) Paused() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.paused
}

// Voices lists the service's voices. With no service the error matches
// ErrUnavailable.
func (s *Synth) Voices(ctx context.Context) ([]Voice, error) {
	if e, err := s.native(); err != nil {
		return nil, err
	} else if e != nil {
		return e.voices(ctx)
	}
	type result struct {
		v   []Voice
		err error
	}
	got := make(chan result, 1)
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, ErrUnavailable
	}
	s.ops = append(s.ops, func() {
		v, err := s.voices()
		got <- result{v, err}
	})
	s.mu.Unlock()
	s.poke()
	select {
	case r := <-got:
		return r.v, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-s.done:
		return nil, ErrUnavailable
	}
}

// Capabilities says what the service can do. With no service the error
// matches ErrUnavailable.
func (s *Synth) Capabilities(ctx context.Context) (Capabilities, error) {
	if e, err := s.native(); err != nil {
		return Capabilities{}, err
	} else if e != nil {
		return e.capabilities(), nil
	}
	got := make(chan error, 1)
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return Capabilities{}, ErrUnavailable
	}
	s.ops = append(s.ops, func() { got <- s.connect() })
	s.mu.Unlock()
	s.poke()
	select {
	case err := <-got:
		if err != nil {
			return Capabilities{}, err
		}
		// SSIP has all of them; word boundaries come from index marks, which
		// the output module in use must support (eSpeak NG does).
		return Capabilities{Boundary: true, Pause: true, Pitch: true, Volume: true}, nil
	case <-ctx.Done():
		return Capabilities{}, ctx.Err()
	case <-s.done:
		return Capabilities{}, ErrUnavailable
	}
}

// Close stops speaking and disconnects. No events follow.
func (s *Synth) Close() error {
	s.mu.Lock()
	s.closed, s.queue, s.cur, s.out = true, nil, nil, nil
	s.mu.Unlock()
	s.poke()
	<-s.done
	return nil
}

func (j *job) event(t Type, code ErrorCode) Event {
	e := Event{Utterance: j.id, Type: t, Code: code}
	if !j.started.IsZero() {
		e.Elapsed = time.Since(j.started)
	}
	return e
}

func (s *Synth) emit(e Event) {
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if s.handler != nil && !closed {
		s.handler(e)
	}
}

// run owns the connection: it sends what the other methods asked for, in
// order, and turns the service's notifications into events.
func (s *Synth) run() {
	defer close(s.done)
	defer s.closeEngine()
	defer func() {
		if s.conn != nil {
			s.conn.close()
		}
	}()
	for {
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			return
		}
		out, ops := s.out, s.ops
		s.out, s.ops = nil, nil
		var next *job
		if len(out) == 0 && len(ops) == 0 && s.cur == nil && !s.paused && len(s.queue) > 0 {
			next, s.queue = s.queue[0], s.queue[1:]
			s.cur = next
		}
		s.mu.Unlock()
		for _, e := range out {
			s.emit(e)
		}
		for _, op := range ops {
			op()
		}
		if next != nil {
			s.speak(next)
		}
		for len(s.backlog) > 0 {
			r := s.backlog[0]
			s.backlog = s.backlog[1:]
			s.notify(r)
		}
		if len(out)+len(ops) > 0 || next != nil {
			continue
		}
		var in <-chan reply
		if s.conn != nil {
			in = s.conn.in
		}
		select {
		case <-s.wake:
		case n := <-s.engineNotes():
			s.note(n)
		case r, ok := <-in:
			if !ok {
				s.drop()
			} else {
				s.notify(r)
			}
		}
	}
}

// drop forgets a lost connection; the running utterance fails.
func (s *Synth) drop() {
	s.conn.close()
	s.conn = nil
	s.mu.Lock()
	if s.cur != nil {
		s.out = append(s.out, s.cur.event(Error, SynthesisFailed))
		s.cur = nil
	}
	s.mu.Unlock()
}

func (s *Synth) connect() error {
	if s.conn != nil {
		return nil
	}
	c, err := dial(s.address)
	if err != nil {
		return err
	}
	s.conn = c
	for _, cmd := range []string{"SET self CLIENT_NAME user:oneplatform:main", "SET self SSML_MODE on", "SET self NOTIFICATION ALL on"} {
		if _, err := s.command(cmd); err != nil {
			if s.conn != nil {
				s.drop()
			}
			return err
		}
	}
	return nil
}

// command sends one SSIP command and waits for its reply, keeping the
// notifications that arrive in between for later.
func (s *Synth) command(line string) (reply, error) {
	if s.conn == nil {
		return reply{}, ErrUnavailable
	}
	if err := s.conn.send(line); err != nil {
		s.drop()
		return reply{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	timeout := time.NewTimer(5 * time.Second)
	defer timeout.Stop()
	for {
		select {
		case r, ok := <-s.conn.in:
			switch {
			case !ok:
				s.drop()
				return reply{}, fmt.Errorf("%w: the service closed the connection", ErrUnavailable)
			case r.code/100 == 7:
				if len(s.backlog) < 1024 {
					s.backlog = append(s.backlog, r)
				}
			case r.code/100 != 2:
				if s.trace {
					fmt.Fprintf(os.Stderr, "speech: the service refused %.200q: %d %.200q\n", line, r.code, r.text)
				}
				return r, fmt.Errorf("speech: the service answered %d %s", r.code, r.text)
			default:
				return r, nil
			}
		case <-timeout.C:
			s.drop()
			return reply{}, fmt.Errorf("%w: the service did not answer", ErrUnavailable)
		}
	}
}

// ssml wraps the words of text in an SSML document with a mark before each, and
// returns where the words are in UTF-16 units.
func ssml(text string) (string, [][2]int) {
	var b strings.Builder
	var words [][2]int
	b.WriteString("<speak>")
	pos, start := 0, -1
	end := func() {
		if start >= 0 {
			words[len(words)-1][1] = pos - start
			start = -1
		}
	}
	for _, r := range text {
		switch {
		case unicode.IsSpace(r):
			end()
			b.WriteByte(' ')
		case unicode.IsControl(r):
		default:
			if start < 0 {
				start = pos
				b.WriteString(`<mark name="` + strconv.Itoa(len(words)) + `"/>`)
				words = append(words, [2]int{start, 0})
			}
			switch r {
			case '<':
				b.WriteString("&lt;")
			case '>':
				b.WriteString("&gt;")
			case '&':
				b.WriteString("&amp;")
			default:
				b.WriteRune(r)
			}
		}
		pos += utf16.RuneLen(r)
	}
	end()
	b.WriteString("</speak>")
	return b.String(), words
}

func scale(v float64) string {
	return strconv.Itoa(int(math.Round(max(-100, min(100, v)))))
}

func (s *Synth) speak(j *job) {
	fail := func(code ErrorCode) {
		s.mu.Lock()
		if s.cur == j {
			s.cur = nil
			s.out = append(s.out, j.event(Error, code))
		}
		s.mu.Unlock()
	}
	if len(j.u.Text) > maxText {
		fail(TextTooLong)
		return
	}
	if strings.TrimSpace(j.u.Text) == "" {
		s.mu.Lock()
		if s.cur == j {
			s.cur = nil
			s.out = append(s.out, j.event(Start, ""), j.event(End, ""))
		}
		s.mu.Unlock()
		return
	}
	e, err := s.native()
	if err != nil {
		fail(SynthesisUnavailable)
		return
	}
	if e != nil {
		if code := e.speak(j.id, j.u); code != "" {
			fail(code)
			return
		}
		s.mu.Lock()
		canceled := s.cur != j
		if !canceled {
			j.msg = "native"
		}
		paused := s.paused
		s.mu.Unlock()
		switch {
		case canceled:
			e.cancel()
		case paused:
			// Pause came while it was starting.
			e.pause()
		}
		return
	}
	if err := s.connect(); err != nil {
		fail(SynthesisUnavailable)
		return
	}
	u := j.u
	rate, pitch, volume := u.Settings()
	// Settings the service refuses are ignored, as the Web Speech API ignores
	// what a voice cannot do.
	if safeWord(u.Lang) {
		s.command("SET self LANGUAGE " + u.Lang)
	}
	if name := strings.TrimPrefix(u.Voice, voicePrefix); u.Voice != "" && !strings.ContainsAny(name, "\r\n") {
		s.command("SET self SYNTHESIS_VOICE " + name)
	}
	s.command("SET self RATE " + scale(ssipRate(rate)))
	s.command("SET self PITCH " + scale((pitch-1)*100))
	if s.silent {
		volume = 0
	}
	s.command("SET self VOLUME " + scale(volume*200-100))
	data, words := ssml(u.Text)
	j.words = words
	if _, err := s.command("SPEAK"); err != nil {
		fail(SynthesisUnavailable)
		return
	}
	// The data holds no line break, so no line of it can end the message early.
	r, err := s.command(data + "\r\n.")
	if err != nil || len(r.data) == 0 {
		fail(SynthesisFailed)
		return
	}
	s.mu.Lock()
	canceled := s.cur != j
	if !canceled {
		j.msg = r.data[0]
	}
	s.mu.Unlock()
	if canceled {
		s.command("CANCEL self")
	}
}

// notify handles an event notification: its data are the message id, the client
// id and, for an index mark, the mark's name.
func (s *Synth) notify(r reply) {
	if len(r.data) < 2 {
		return
	}
	s.mu.Lock()
	j := s.cur
	if j == nil || j.msg == "" || j.msg != r.data[0] {
		s.mu.Unlock()
		return
	}
	var e Event
	switch r.code {
	case 700:
		if len(r.data) < 3 {
			s.mu.Unlock()
			return
		}
		n, err := strconv.Atoi(r.data[2])
		if err != nil || n < 0 || n >= len(j.words) {
			s.mu.Unlock()
			return
		}
		e = j.event(Boundary, "")
		e.CharIndex, e.CharLength = j.words[n][0], j.words[n][1]
	case 701:
		j.started = time.Now()
		e = j.event(Start, "")
	case 702:
		e = j.event(End, "")
		s.cur = nil
	case 703:
		// Cancel has already let go of the utterances it ended, so this one
		// was stopped from outside.
		e = j.event(Error, Interrupted)
		s.cur = nil
	case 704:
		e = j.event(Pause, "")
	case 705:
		e = j.event(Resume, "")
	default:
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()
	s.emit(e)
}

// ssipRate puts the web's rate, 0.1 to 10, on SSIP's -100 to 100: each side of
// the normal rate is linear.
func ssipRate(rate float64) float64 {
	if rate < 1 {
		return (rate - 1) / 0.9 * 100
	}
	return (rate - 1) / 9 * 100
}

const voicePrefix = "speechd:"

func safeWord(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if !(r == '-' || r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
			return false
		}
	}
	return true
}

func (s *Synth) voices() ([]Voice, error) {
	if err := s.connect(); err != nil {
		return nil, err
	}
	r, err := s.command("LIST SYNTHESIS_VOICES")
	if err != nil {
		return nil, err
	}
	out := make([]Voice, 0, len(r.data))
	for _, line := range r.data {
		f := strings.Split(line, "\t")
		if len(f) < 2 || f[0] == "" {
			continue
		}
		out = append(out, Voice{URI: voicePrefix + f[0], Name: f[0], Lang: f[1], Local: true})
	}
	return out, nil
}
