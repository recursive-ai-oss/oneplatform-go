// Package permission asks what a program may use of the things a system keeps
// behind the user's consent: camera, microphone, location and notifications.
//
//   - macOS asks the user, once, as a phone does.
//   - Windows reports the privacy switches of Settings; a program that is not
//     packaged cannot raise a prompt, so [Request] answers as [Check] does.
//   - Linux has no such consent outside a sandbox: everything is [Granted].
//     In a Flatpak the camera is asked for through the camera portal.
//   - In a web page everything is [Granted]: the browser asks when the
//     capability is used.
//
// Other systems answer [ErrUnavailable].
//
// A macOS application bundle must say in its Info.plist why it uses the camera,
// the microphone or the location, or the system refuses it.
package permission

import (
	"context"
	"errors"
	"fmt"

	"recursiveai.org/go/oneplatform/internal/errs"
)

// Kind is something a permission covers.
type Kind uint8

// The permissions.
const (
	Camera Kind = iota + 1
	Microphone
	// Location is the position while the app is in use.
	Location
	Notifications
)

var kindNames = [...]string{Camera: "Camera", Microphone: "Microphone", Location: "Location", Notifications: "Notifications"}

// String returns the kind's name, such as "Camera".
func (k Kind) String() string {
	if k >= Camera && k <= Notifications {
		return kindNames[k]
	}
	return fmt.Sprintf("Kind(%d)", uint8(k))
}

// Status is where a permission stands.
type Status uint8

// The statuses.
const (
	// NotDetermined means the user has not been asked.
	NotDetermined Status = iota
	// Denied means the user refused. Only the system's settings can change it.
	Denied
	// Granted means the app may use it.
	Granted
	// Restricted means a policy forbids it, whatever the user says.
	Restricted
)

var statusNames = [...]string{"NotDetermined", "Denied", "Granted", "Restricted"}

// String returns the status's name, such as "Denied".
func (s Status) String() string {
	if int(s) < len(statusNames) {
		return statusNames[s]
	}
	return fmt.Sprintf("Status(%d)", uint8(s))
}

var (
	// ErrUnavailable means this system, or this program as it is packaged, has
	// no such permission to ask for.
	ErrUnavailable = errs.Unsupported("permission: not available")
	// ErrInvalid means the value is not a [Kind].
	ErrInvalid = errors.New("permission: not a permission")
	// ErrDenied is what every [*DeniedError] matches.
	ErrDenied = errors.New("permission: not granted")
)

// DeniedError is something the app could not do for want of a permission.
type DeniedError struct {
	Kind   Kind
	Status Status
}

func (e *DeniedError) Error() string {
	return fmt.Sprintf("permission: %v is %v", e.Kind, e.Status)
}

// Is matches [ErrDenied].
func (e *DeniedError) Is(target error) bool { return target == ErrDenied }

// Check returns where the permission stands, without asking the user.
func Check(ctx context.Context, k Kind) (Status, error) {
	if err := valid(ctx, k); err != nil {
		return NotDetermined, err
	}
	return check(ctx, k)
}

// Request asks the user for the permission where that has not been done, and
// returns where it then stands: a refusal is a status, not an error. It blocks
// until the user answers or ctx ends, so call it away from the goroutine that
// draws (on macOS the main goroutine must keep pumping events meanwhile). The
// system asks only once: later calls answer at once.
func Request(ctx context.Context, k Kind) (Status, error) {
	if err := valid(ctx, k); err != nil {
		return NotDetermined, err
	}
	return request(ctx, k)
}

func valid(ctx context.Context, k Kind) error {
	if k < Camera || k > Notifications {
		return fmt.Errorf("%w: %v", ErrInvalid, k)
	}
	return ctx.Err()
}
