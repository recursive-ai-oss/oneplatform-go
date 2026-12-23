// Package share hands text, a web address and files to the system's own share
// interface. Windows and macOS have one. There is no freedesktop sharing standard, so on
// Linux (and in the browser) [Share] returns an error matching
// [ErrUnavailable] and errors.ErrUnsupported: offer "Copy link" or "Save as"
// instead.
package share

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"recursiveai.org/go/oneplatform/internal/errs"
	"slices"
	"strconv"
	"strings"
)

// Limits on a request.
const (
	MaxFiles     = 20
	MaxFileBytes = 64 << 20
)

// ErrInvalid is returned for a request or a file that breaks a rule.
var ErrInvalid = errors.New("share: invalid request")

// ErrUnavailable matches every [*UnavailableError]. It also matches
// errors.ErrUnsupported.
var ErrUnavailable = errs.Unsupported("share: this system cannot share")

// UnavailableError says the system cannot share, or cannot share this.
type UnavailableError struct {
	// Reason says why, for a person to read.
	Reason string
}

// Error returns the reason.
func (e *UnavailableError) Error() string { return "share: " + e.Reason }

// Is reports whether target is [ErrUnavailable] or errors.ErrUnsupported.
func (e *UnavailableError) Is(target error) bool {
	return target == ErrUnavailable || target == errors.ErrUnsupported
}

// File is one file to share: a path, or bytes held in memory.
type File struct {
	// Name is the file name the receiver sees.
	Name string
	// Type is the MIME type.
	Type string
	// Path is the file on disk; empty for one made from bytes.
	Path string
	// Data is the content of a file made from bytes.
	Data []byte
}

func checkType(t string) error {
	major, minor, ok := strings.Cut(t, "/")
	if !ok || major == "" || minor == "" || strings.ContainsAny(t, " \r\n\x00") {
		return fmt.Errorf("%w: MIME type %q", ErrInvalid, t)
	}
	return nil
}

// FileFromBytes makes a shared file from data, which is not copied. Folders in
// name are dropped.
func FileFromBytes(name, mimeType string, data []byte) (File, error) {
	name = path.Base(strings.ReplaceAll(name, `\`, "/"))
	if name == "." || name == "/" || name == ".." {
		return File{}, fmt.Errorf("%w: a file needs a name", ErrInvalid)
	}
	if len(data) > MaxFileBytes {
		return File{}, fmt.Errorf("%w: %q is larger than %d bytes", ErrInvalid, name, MaxFileBytes)
	}
	return File{Name: name, Type: mimeType, Data: data}, checkType(mimeType)
}

// FileFromPath makes a shared file from a file on disk; an empty name uses the
// file's own.
func FileFromPath(file, mimeType, name string) (File, error) {
	if file == "" {
		return File{}, fmt.Errorf("%w: empty path", ErrInvalid)
	}
	st, err := os.Stat(file)
	if err != nil {
		return File{}, err
	}
	if !st.Mode().IsRegular() || st.Size() > MaxFileBytes {
		return File{}, fmt.Errorf("%w: %q is not a file of at most %d bytes", ErrInvalid, file, MaxFileBytes)
	}
	if name == "" {
		name = filepath.Base(file)
	}
	return File{Name: name, Type: mimeType, Path: file}, checkType(mimeType)
}

// Request is what to share: at least one of Text, URL and Files.
type Request struct {
	// Text is plain text; empty for none.
	Text string
	// Title heads the share interface where it has a heading.
	Title string
	// URL is an absolute address, not a file: one.
	URL   string
	Files []File
}

// Validate reports whether the request can be shared, as [Share] does.
func (r Request) Validate() error {
	if r.Text == "" && r.URL == "" && len(r.Files) == 0 {
		return fmt.Errorf("%w: nothing to share", ErrInvalid)
	}
	if r.URL != "" {
		u, err := url.Parse(r.URL)
		if err != nil || !u.IsAbs() || u.Scheme == "file" {
			return fmt.Errorf("%w: %q is not an absolute, non-file address", ErrInvalid, r.URL)
		}
	}
	if len(r.Files) > MaxFiles {
		return fmt.Errorf("%w: %d files, at most %d", ErrInvalid, len(r.Files), MaxFiles)
	}
	if slices.ContainsFunc(r.Files, func(f File) bool { return f.Name == "" || f.Type == "" || len(f.Data) > MaxFileBytes }) {
		return fmt.Errorf("%w: a file without a name or type, or too large", ErrInvalid)
	}
	return nil
}

// Status says how a share that was shown ended.
type Status uint8

const (
	// Completed: the person chose a target. It does not say that the target
	// went on to deliver anything.
	Completed Status = iota + 1
	// Canceled: the interface was closed without a choice.
	//
	// Windows does not always say that its interface was closed. [Share] then
	// takes it as closed once a window of the program has been in front again,
	// or the interface has been off the screen, for two seconds with no choice
	// heard of. Copying from the interface, for instance its "Copy link", is
	// not a choice of target. If none of this can be seen, as when the person
	// leaves the interface open, Share waits until they come back to the
	// program or its context ends: give it a context that can.
	// The interface of Windows can stay open over the window when the person
	// clicks elsewhere, and a context that ends does not close it.
	Canceled
)

// String returns the status's name.
func (s Status) String() string {
	switch s {
	case Completed:
		return "Completed"
	case Canceled:
		return "Canceled"
	}
	return "Status(" + strconv.Itoa(int(s)) + ")"
}

// Share shows the system's share interface for r. A request that breaks a rule
// matches [ErrInvalid]; a system that cannot share is an [*UnavailableError].
// The status is zero whenever the error is not nil.
//
// On Windows the interface opens over the program's window in use, so there
// must be one, and Share returns when the person has chosen a target or closed
// it: call it from a goroutine of its own if the program has to keep pumping.
// [Canceled] describes how a dismissal is noticed.
//
// On macOS the services menu opens under the middle of the program's window in
// use, so there must be one, and Share returns when the person has chosen a
// service or closed the menu; called on the main goroutine it keeps the
// program's events moving meanwhile. Files are copied to a temporary folder
// that the next share replaces.
func Share(ctx context.Context, r Request) (Status, error) {
	if err := r.Validate(); err != nil {
		return 0, err
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	return system(ctx, r)
}
