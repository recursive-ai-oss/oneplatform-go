package oneplatform

import (
	"errors"
	"fmt"
	"math"
	"slices"

	"recursiveai.org/go/oneplatform/a11y"
	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"
)

// AutofillKind is the sort of control a field is.
type AutofillKind uint8

// The field kinds.
const (
	FieldText AutofillKind = iota
	FieldToggle
	FieldList
	FieldDate
)

// AutofillField describes one field of the form the program has focused, so the
// system's autofill or a password manager can offer to fill it.
type AutofillField struct {
	// ID names the field in [event.AutofillFill]; it is above 0 and unique.
	ID   int
	Kind AutofillKind
	Hint AutofillHint
	// Bounds is the field's rectangle in the window, in logical pixels.
	Bounds a11y.Rect
	Value  string
	Label  string
	// Secret marks a value the system must not show.
	Secret bool
	// Hidden marks a field that is part of the form but not on screen.
	Hidden bool
}

// Password reports whether the field holds a password: a secret field or one
// hinted as a current or new password.
func (f AutofillField) Password() bool {
	return f.Secret || f.Hint == HintCurrentPassword || f.Hint == HintNewPassword
}

// AutofillSupport says what the system does with described fields.
type AutofillSupport uint8

// The capability flags.
const (
	// SupportHints: the system is told what each field holds.
	SupportHints AutofillSupport = 1 << iota
	// SupportFill: the system can write values, as [event.AutofillFill].
	SupportFill
	// SupportSave: the system can offer to save a submitted form.
	SupportSave
	// SupportAccessibility: password managers reach the fields through the
	// window's accessibility tree.
	SupportAccessibility
)

// MaxAutofillFields is the most fields one window describes.
const MaxAutofillFields = 500

// ErrAutofillField is matched by the error [Window.SetAutofillFields] returns
// for a list that breaks a rule.
var ErrAutofillField = errors.New("oneplatform: invalid autofill field")

// AutofillSupport reports what this system does with autofill fields: macOS
// takes hints and reaches the fields through accessibility, Windows through
// accessibility only, Linux does nothing, and in a browser the page's own
// inputs are filled by the browser. The headless backend does everything, with
// [Injector.Autofill] standing in for the system.
func (w *Window) AutofillSupport() AutofillSupport {
	switch w.app.be.Kind() {
	case backend.Headless:
		return SupportHints | SupportFill | SupportSave | SupportAccessibility
	}
	return autofillSupport
}

// SetAutofillFields describes the focused form and which field has the focus (0
// for none). Call it when the set, a value or the focus changes; an empty list
// ends the session. A list with more than [MaxAutofillFields] fields, a
// repeated or non-positive ID, or bounds that are negative or not finite is
// refused with [ErrAutofillField] and changes nothing.
func (w *Window) SetAutofillFields(fields []AutofillField, focused int) error {
	if len(fields) > MaxAutofillFields {
		return fmt.Errorf("%w: %d fields, at most %d", ErrAutofillField, len(fields), MaxAutofillFields)
	}
	seen := make(map[int]bool, len(fields))
	for _, f := range fields {
		if f.ID <= 0 || seen[f.ID] {
			return fmt.Errorf("%w: ID %d is repeated or not positive", ErrAutofillField, f.ID)
		}
		seen[f.ID] = true
		for _, v := range []float64{f.Bounds.X, f.Bounds.Y, f.Bounds.Width, f.Bounds.Height} {
			if !(v >= 0 && v <= math.MaxInt32) {
				return fmt.Errorf("%w: field %d has bounds that are negative or not finite", ErrAutofillField, f.ID)
			}
		}
	}
	if !seen[focused] {
		focused = 0
	}
	w.fields, w.focusedField = slices.Clone(fields), focused
	return nil
}

// CompleteAutofill says the described form was submitted: a system that saves
// passwords may offer to.
func (w *Window) CompleteAutofill() { w.completed++; w.focusedField = 0 }

// CancelAutofill says the described form was abandoned.
func (w *Window) CancelAutofill() { w.cancelled++; w.focusedField = 0 }

// AutofillFields returns the fields the window has described and the focused
// one's ID.
func (j *Injector) AutofillFields(win *Window) ([]AutofillField, int) {
	return slices.Clone(win.fields), win.focusedField
}

// AutofillEnds counts the forms the window has completed and cancelled.
func (j *Injector) AutofillEnds(win *Window) (completed, cancelled int) {
	return win.completed, win.cancelled
}

// Autofill writes text into the described field with ID field, as the system's
// autofill would.
func (j *Injector) Autofill(win *Window, field int, text string) {
	j.post(event.AutofillFill{Target: tgt(win), Field: field, Text: text})
}
