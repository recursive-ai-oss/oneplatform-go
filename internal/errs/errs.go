// Package errs holds the error values several packages share.
package errs

import "errors"

// ErrCanceled means the person dismissed a dialog or prompt, or refused what it
// asked. It is not context.Canceled, which is the program's own decision.
var ErrCanceled = errors.New("canceled by the user")

// Unsupported returns a distinct error value that also matches
// errors.ErrUnsupported, for a sentinel meaning "this system can't".
func Unsupported(msg string) error { return &unsupported{msg} }

type unsupported struct{ msg string }

func (e *unsupported) Error() string        { return e.msg }
func (e *unsupported) Is(target error) bool { return target == errors.ErrUnsupported }
