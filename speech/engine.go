package speech

import (
	"context"
	"time"
)

// engine is the speech service of a system that has one of its own, in place
// of Speech Dispatcher. speak, pause, resume, cancel and close are called from
// the Synth's goroutine, voices and capabilities from any.
type engine interface {
	// speak starts the utterance, one at a time; its events carry id. It
	// answers an error code when it cannot start.
	speak(id int, u Utterance) ErrorCode
	pause()
	resume()
	// cancel ends the utterance being spoken.
	cancel()
	voices(context.Context) ([]Voice, error)
	capabilities() Capabilities
	// notes is where the events arrive.
	notes() <-chan note
	close()
}

// note is one event of an engine.
type note struct {
	id            int
	t             Type
	index, length int // of a Boundary, in UTF-16 units
	code          ErrorCode
}

// native returns the system's engine, made when first needed, or nil where
// Speech Dispatcher is the service: on Linux, and wherever an address was
// named.
func (s *Synth) native() (engine, error) {
	if s.open == nil || s.address != "" {
		return nil, nil
	}
	s.engineMu.Lock()
	defer s.engineMu.Unlock()
	if s.engine == nil {
		if s.engineClosed {
			return nil, ErrUnavailable
		}
		e, err := s.open(s.silent)
		if err != nil {
			return nil, err
		}
		s.engine = e
	}
	return s.engine, nil
}

func (s *Synth) closeEngine() {
	s.engineMu.Lock()
	defer s.engineMu.Unlock()
	if s.engine != nil {
		s.engine.close()
	}
	s.engine, s.engineClosed = nil, true
}

// engineNotes is the channel of the engine in use, nil without one.
func (s *Synth) engineNotes() <-chan note {
	s.engineMu.Lock()
	defer s.engineMu.Unlock()
	if s.engine == nil {
		return nil
	}
	return s.engine.notes()
}

// control pauses, resumes or cancels what is being spoken.
func (s *Synth) control(command string) {
	e, err := s.native()
	switch {
	case err != nil:
	case e == nil:
		s.command(command + " self")
	case command == "PAUSE":
		e.pause()
	case command == "RESUME":
		e.resume()
	default:
		e.cancel()
	}
}

func (s *Synth) note(n note) {
	s.mu.Lock()
	j := s.cur
	if j == nil || j.id != n.id {
		s.mu.Unlock()
		return
	}
	if n.t == Start {
		j.started = time.Now()
	}
	e := j.event(n.t, n.code)
	e.CharIndex, e.CharLength = n.index, n.length
	if n.t == End || n.t == Error {
		s.cur = nil
	}
	s.mu.Unlock()
	s.emit(e)
}
