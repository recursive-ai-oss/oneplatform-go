package shell

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Phones only: the date and option sheets, and lasting grants on picked
// documents. On a desktop and in a browser [PickersAvailable] is false,
// [PickDate] and [PickOptions] return an [*UnavailableError], and no call
// returns a [*PersistedAccessError].

// DateKind is what a date picker asks for.
type DateKind uint8

// The kinds of [DatePicker].
const (
	PickDay DateKind = iota
	PickTime
	PickDayAndTime
	PickMonth
	PickWeek
)

// DatePicker describes a date or time sheet.
type DatePicker struct {
	// Kind is what to ask for.
	Kind DateKind
	// Initial is shown first; zero is now.
	Initial time.Time
	// Min and Max bound the answer; zero is no bound.
	Min, Max time.Time
}

// PickerItem is one choice of an option sheet.
type PickerItem struct {
	// Label is the text shown.
	Label string
	// Group puts the item under a heading.
	Group    string
	Disabled bool
}

// OptionPicker describes a sheet of choices.
type OptionPicker struct {
	// Items are the choices, in order.
	Items []PickerItem
	// Selected holds the indices chosen when it opens.
	Selected []int
	Multiple bool
}

// ErrInvalidPicker means a picker's description makes no sense.
var ErrInvalidPicker = errors.New("shell: invalid picker")

const maxPickerItems = 10000

// PickersAvailable reports whether the system has date and option sheets. No
// desktop system or browser has them.
func PickersAvailable() bool { return false }

// PickDate shows the system's date or time sheet. Where
// [PickersAvailable] is false it returns a [*UnavailableError].
func PickDate(ctx context.Context, p DatePicker) (time.Time, error) {
	if p.Kind > PickWeek || !p.Min.IsZero() && !p.Max.IsZero() && p.Max.Before(p.Min) {
		return time.Time{}, fmt.Errorf("%w: the kind or the bounds", ErrInvalidPicker)
	}
	return time.Time{}, noPicker(ctx, "date picker")
}

// PickOptions shows the system's sheet of choices and returns the indices the
// user chose. Where [PickersAvailable] is false it returns a
// [*UnavailableError].
func PickOptions(ctx context.Context, p OptionPicker) ([]int, error) {
	if len(p.Items) == 0 || len(p.Items) > maxPickerItems || !p.Multiple && len(p.Selected) > 1 {
		return nil, fmt.Errorf("%w: the items or the selection", ErrInvalidPicker)
	}
	for _, i := range p.Selected {
		if i < 0 || i >= len(p.Items) {
			return nil, fmt.Errorf("%w: no item %d", ErrInvalidPicker, i)
		}
	}
	return nil, noPicker(ctx, "option picker")
}

func noPicker(ctx context.Context, service string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return &UnavailableError{Service: service, Requirement: "this system has none; show a popup in the program"}
}

// PersistProblem says why access to a picked document cannot be kept, or
// taken up again.
type PersistProblem uint8

// The problems of a lasting grant.
const (
	// PersistRevoked means the grant is gone: given back, revoked by the
	// user, cleared with the program's data or pushed out by newer ones.
	PersistRevoked PersistProblem = iota + 1
	// PersistNotFound means the grant holds but the document is gone.
	PersistNotFound
	// PersistInvalid means the address is not one this system made.
	PersistInvalid
	// PersistLimitReached means the system holds no more grants.
	PersistLimitReached
	// PersistNotSupported means the provider of the document gives none.
	PersistNotSupported
)

var persistProblems = [...]string{"no problem", "revoked", "not found", "not a document address", "too many grants", "not supported"}

// String describes the problem.
func (p PersistProblem) String() string {
	if int(p) >= len(persistProblems) {
		return "unknown problem"
	}
	return persistProblems[p]
}

// PersistedAccessError is a lasting grant on a document that failed. Lasting
// grants are how phones let a program open a document again in a later run;
// on desktop systems the path is enough and no call returns this.
type PersistedAccessError struct {
	// Address is the document's stored address.
	Address string
	Problem PersistProblem
}

// Error names the document and the problem.
func (e *PersistedAccessError) Error() string {
	return "shell: lasting access to " + e.Address + ": " + e.Problem.String()
}
