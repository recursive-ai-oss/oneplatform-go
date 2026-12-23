// Package presence asks the person at the machine to prove they are there,
// with the system's own biometric or device-credential prompt. macOS asks with
// Touch ID or the account password (LocalAuthentication). Linux and Windows
// have no such prompt wired here and answer [NotAvailable]; an app falls back
// to its own password check.
package presence

import (
	"context"
	"errors"
)

// Result is the outcome of a presence check.
type Result uint8

const (
	// NotAvailable means the system cannot check.
	NotAvailable Result = iota
	// Available means a check can be raised ([Can] only).
	Available
	// Confirmed means the person proved their presence.
	Confirmed
	// Canceled means the person dismissed the prompt.
	Canceled
	// Failed means the person could not be verified: the system refused.
	Failed
	// NotEnrolled means the device could check but nothing is set up: no
	// finger enrolled, or no password.
	NotEnrolled
	// LockedOut means too many failed attempts have locked the sensor.
	LockedOut
)

// String returns the result's name.
func (r Result) String() string {
	switch r {
	case Available:
		return "Available"
	case Confirmed:
		return "Confirmed"
	case Canceled:
		return "Canceled"
	case Failed:
		return "Failed"
	case NotEnrolled:
		return "NotEnrolled"
	case LockedOut:
		return "LockedOut"
	}
	return "NotAvailable"
}

// ErrNoReason is returned by [Confirm] without a reason to show.
var ErrNoReason = errors.New("presence: a reason is required")

// Options configures a check.
type Options struct {
	// Title heads the prompt where the system shows one.
	Title string
	// DeviceCredential also accepts the device's PIN or password.
	DeviceCredential bool
}

// Can reports whether [Confirm] can raise a prompt: [Available], [NotEnrolled],
// [LockedOut] or [NotAvailable]. It shows nothing.
func Can(ctx context.Context, o Options) (Result, error) {
	if err := ctx.Err(); err != nil {
		return NotAvailable, err
	}
	return can(o)
}

// Confirm asks the person to confirm their presence; reason says why and must
// not be empty. The answer is [Confirmed], [Canceled], [Failed],
// [NotEnrolled], [LockedOut] or [NotAvailable]. It blocks while the system's
// prompt is up, so do not call it on the UI thread; ending ctx takes the prompt
// down and returns the context's error.
func Confirm(ctx context.Context, reason string, o Options) (Result, error) {
	if reason == "" {
		return NotAvailable, ErrNoReason
	}
	if err := ctx.Err(); err != nil {
		return NotAvailable, err
	}
	return confirm(ctx, reason, o)
}
