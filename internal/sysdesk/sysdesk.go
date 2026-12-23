// Package sysdesk holds what the system-wide input and capture packages share:
// the errors that say what is missing and how to get it, and the backend
// choice from the session's environment.
package sysdesk

import (
	"recursiveai.org/go/oneplatform/internal/errs"

	"errors"
	"os"
)

// ErrUnavailable matches every error that says a service or permission is
// missing: use errors.Is.
var ErrUnavailable = errs.Unsupported("unavailable")

// ErrPermission matches the errors that need the user to grant something.
var ErrPermission = errors.New("permission needed")

// UnavailableError says a service the call needs is missing and what would
// provide it.
type UnavailableError struct {
	// Service names what is missing, for example "System-wide input".
	Service string
	// Requirement says how to get it.
	Requirement string
}

// Error implements error.
func (e *UnavailableError) Error() string {
	return e.Service + " is unavailable: " + e.Requirement
}

// Is makes errors.Is match ErrUnavailable and errors.ErrUnsupported.
func (e *UnavailableError) Is(target error) bool {
	return target == ErrUnavailable || target == errors.ErrUnsupported
}

// PermissionError says the user has to grant something before the call can
// work: a consent dialog was declined, or an OS permission is off.
type PermissionError struct {
	// Permission names the permission, for example "Remote desktop access".
	Permission string
	// Detail says how to grant it or what happened.
	Detail string
}

// Error implements error.
func (e *PermissionError) Error() string {
	if e.Detail == "" {
		return e.Permission + " was not granted"
	}
	return e.Permission + " was not granted: " + e.Detail
}

// Is makes errors.Is match both ErrPermission and ErrUnavailable.
func (e *PermissionError) Is(target error) bool {
	return target == ErrPermission || target == ErrUnavailable
}

// WaylandSession reports whether the environment describes a Wayland session
// the way the backend choice reads it: WAYLAND_DISPLAY is set, or there is no
// DISPLAY.
func WaylandSession() bool {
	return os.Getenv("WAYLAND_DISPLAY") != "" || os.Getenv("DISPLAY") == ""
}
