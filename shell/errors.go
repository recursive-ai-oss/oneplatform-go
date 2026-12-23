package shell

import (
	"recursiveai.org/go/oneplatform/internal/errs"

	"errors"
	"fmt"

	"recursiveai.org/go/oneplatform/dbus"
)

var (
	// ErrUnavailable matches every [*UnavailableError] under errors.Is.
	ErrUnavailable = errs.Unsupported("shell: service unavailable")
	// ErrCanceled is returned when the user dismissed a dialog or refused a
	// request (the portals' response code 1).
	ErrCanceled = errs.ErrCanceled
	// ErrInvalidURL is returned by [Desktop.OpenURL] for an address that is
	// not an absolute http, https, mailto or tel address.
	ErrInvalidURL = errors.New("shell: not an absolute http, https, mailto or tel address")
	// ErrInvalidShortcut is returned for a shortcut with no ID, no trigger or
	// a trigger that cannot be read.
	ErrInvalidShortcut = errors.New("shell: invalid shortcut")
	// ErrInvalidID is returned for an application id that is not a valid
	// D-Bus well-known name.
	ErrInvalidID = errors.New("shell: invalid application id")
	// ErrClosed is returned by calls on a service that was closed.
	ErrClosed = errors.New("shell: closed")
	// ErrInvalidFilter is returned for a file dialog filter the system cannot
	// honour.
	ErrInvalidFilter = errors.New("shell: invalid file filter")
)

// UnavailableError says that a service the call needs is not there: not on
// the bus, not implemented by the portal backend, or not permitted.
type UnavailableError struct {
	// Service names what is missing, for example
	// "org.freedesktop.portal.GlobalShortcuts" or "Notifications".
	Service string
	// Interface and BusName are the D-Bus interface that is missing and the
	// bus name that should have served it, for example
	// "org.freedesktop.portal.Screenshot" and "org.freedesktop.portal.Desktop".
	// Both are empty when what is missing is not on D-Bus.
	Interface, BusName string
	// Requirement says what the user or the system must provide.
	Requirement string
	// Err is the underlying error, if any.
	Err error
}

// Error implements error.
func (e *UnavailableError) Error() string {
	s := e.Service + " is not available"
	if e.Requirement != "" {
		s += ": " + e.Requirement
	}
	if e.Err != nil {
		s += " (" + e.Err.Error() + ")"
	}
	return s
}

// Unwrap returns the underlying error.
func (e *UnavailableError) Unwrap() error { return e.Err }

// Is reports whether target is [ErrUnavailable] or errors.ErrUnsupported.
func (e *UnavailableError) Is(target error) bool {
	return target == ErrUnavailable || target == errors.ErrUnsupported
}

// NotificationsDisabledError says the system has notifications switched off
// for the application, so a notification was not shown.
type NotificationsDisabledError struct {
	// Setting names the system's reason: "DisabledForApplication",
	// "DisabledForUser", "DisabledByGroupPolicy" or "DisabledByManifest" on
	// Windows (the NotificationSetting values); "DisabledForApplication" on
	// macOS when the user has not allowed them in System Settings,
	// Notifications.
	Setting string
}

// Error implements error.
func (e *NotificationsDisabledError) Error() string {
	return "shell: notifications are disabled (" + e.Setting + ")"
}

// Is reports whether target is [ErrUnavailable].
func (e *NotificationsDisabledError) Is(target error) bool { return target == ErrUnavailable }

// PortalError is a portal request that ended other than by success or
// cancellation (response code 2 and above).
type PortalError struct {
	// Service is the portal interface called.
	Service string
	// Response is the response code the portal sent.
	Response uint32
}

// Error implements error.
func (e *PortalError) Error() string {
	return fmt.Sprintf("shell: %s request ended with response %d", e.Service, e.Response)
}

// missingService reports whether err says the bus name, object or interface
// the call addressed does not exist, which is how an absent service answers.
func missingService(err error) bool {
	var e *dbus.Error
	if !errors.As(err, &e) {
		return false
	}
	switch e.Name {
	case dbus.ErrorNameServiceUnknown, dbus.ErrorNameNameHasNoOwner, dbus.ErrorNameUnknownMethod,
		dbus.ErrorNameUnknownInterface, dbus.ErrorNameUnknownObject, "org.freedesktop.portal.Error.NotFound":
		return true
	}
	return false
}

// unavailable wraps a missing-service error as an [*UnavailableError] naming
// the interface and the service that should have served it; other errors pass
// through unchanged.
func unavailable(err error, iface, service, requirement string) error {
	if missingService(err) {
		return &UnavailableError{
			Service:     iface,
			Interface:   iface,
			BusName:     service,
			Requirement: requirement + " (" + iface + " not available on the session bus, service " + service + ")",
			Err:         err,
		}
	}
	return err
}

func asDBusError(err error, target **dbus.Error) bool { return errors.As(err, target) }
