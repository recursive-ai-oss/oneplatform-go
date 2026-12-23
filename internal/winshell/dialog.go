//go:build windows

package winshell

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

// ErrCancelled means the user dismissed the dialog.
var ErrCancelled = errors.New("winshell: cancelled")

// DialogKind picks open, folder or save.
type DialogKind uint8

// Dialog kinds.
const (
	OpenFile DialogKind = iota
	OpenFolder
	SaveFile
)

// Filter is one file type entry.
type Filter struct {
	Name  string
	Globs []string
}

// DialogSpec describes a common file dialog.
type DialogSpec struct {
	Kind        DialogKind
	Title       string
	AcceptLabel string
	// Owner is the HWND the dialog is modal to; 0 for none.
	Owner         uintptr
	StartDir      string
	FileName      string
	Filters       []Filter
	CurrentFilter int // index into Filters, or -1
	Multiple      bool
}

const (
	fosOverwritePrompt = 0x2
	fosPickFolders     = 0x20
	fosForceFileSystem = 0x40
	fosAllowMulti      = 0x200
	fosPathMustExist   = 0x800
	fosFileMustExist   = 0x1000

	hrCancelled = w32.HRESULT(-2147023673) // HRESULT_FROM_WIN32(ERROR_CANCELLED)
)

// RunDialog shows the dialog on a thread of its own and waits for the answer.
// The common dialogs need a single-threaded COM apartment, which the loop
// thread does not provide. Cancelling ctx closes the dialog and returns
// ctx.Err().
func RunDialog(ctx context.Context, s DialogSpec) ([]string, error) {
	type result struct {
		paths []string
		err   error
	}
	out := make(chan result, 1)
	tid := make(chan uint32, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		tid <- w32.CurrentThreadID()
		if h := w32.CoInitialize(false); h.Failed() {
			out <- result{err: fmt.Errorf("winshell: COM: %w", h)}
			return
		}
		defer w32.CoUninitialize()
		p, err := showDialog(s)
		out <- result{p, err}
	}()
	t := <-tid
	select {
	case r := <-out:
		return r.paths, r.err
	case <-ctx.Done():
		// The window may not be there yet, so ask until the dialog is gone.
		for {
			w32.EnumThreadWindows(t, func(h uintptr) bool {
				if w32.ClassName(h) == "#32770" { // the dialog box class
					w32.PostMessage(h, wmClose, 0, 0)
				}
				return true
			})
			select {
			case <-out:
				return nil, ctx.Err()
			case <-time.After(100 * time.Millisecond):
			}
		}
	}
}

func showDialog(s DialogSpec) ([]string, error) {
	clsid := &w32.CLSID_FileOpenDialog
	if s.Kind == SaveFile {
		clsid = &w32.CLSID_FileSaveDialog
	}
	dlg, h := w32.CoCreateInstance(clsid, &w32.IID_IFileDialog)
	if h.Failed() || dlg == 0 {
		return nil, fmt.Errorf("winshell: file dialog: %w", h)
	}
	defer w32.Release(dlg)

	w32.DialogOptions(dlg, func(o uint32) uint32 {
		o |= fosForceFileSystem | fosPathMustExist
		switch s.Kind {
		case OpenFile:
			o |= fosFileMustExist
		case OpenFolder:
			o |= fosPickFolders
		case SaveFile:
			o |= fosOverwritePrompt
		}
		if s.Multiple && s.Kind != SaveFile {
			o |= fosAllowMulti
		}
		return o
	})
	if s.Title != "" {
		w32.DialogString(dlg, 17, s.Title) // SetTitle
	}
	if s.AcceptLabel != "" {
		w32.DialogString(dlg, 18, s.AcceptLabel) // SetOkButtonLabel
	}
	if s.FileName != "" {
		w32.DialogString(dlg, 15, s.FileName) // SetFileName
	}
	start := s.StartDir
	if start == "" {
		// Without one the shell reopens the folder it remembers for the
		// program, which may be gone; the working directory always is not.
		start, _ = os.Getwd()
	}
	if start != "" {
		// A folder that does not exist makes the shell raise its own "Location is
		// not available" box, so only a real folder is offered.
		dir := filepath.Clean(start)
		if fi, err := os.Stat(dir); err == nil && fi.IsDir() {
			w32.DialogSetFolder(dlg, dir)
		}
	}
	if len(s.Filters) > 0 && s.Kind != OpenFolder {
		specs := make([]w32.FilterSpec, len(s.Filters))
		for i, f := range s.Filters {
			globs := strings.Join(f.Globs, ";")
			if globs == "" {
				globs = "*.*"
			}
			n, g := w32.UTF16(f.Name), w32.UTF16(globs)
			specs[i] = w32.FilterSpec{Name: &n[0], Spec: &g[0]}
		}
		w32.DialogSetFileTypes(dlg, specs)
		cur := 0
		if s.CurrentFilter >= 0 && s.CurrentFilter < len(s.Filters) {
			cur = s.CurrentFilter
		}
		w32.VtblCall(dlg, 5, uintptr(cur+1)) // SetFileTypeIndex is 1-based
		if s.Kind == SaveFile {
			if ext := defaultExt(s.Filters[0]); ext != "" {
				w32.DialogString(dlg, 22, ext) // SetDefaultExtension
			}
		}
	}
	if h := w32.VtblCall(dlg, 3, s.Owner); h.Failed() { // Show
		if h == hrCancelled {
			return nil, ErrCancelled
		}
		return nil, fmt.Errorf("winshell: file dialog: %w", h)
	}
	if s.Kind != SaveFile && s.Multiple {
		return w32.DialogResults(dlg), nil
	}
	if p, ok := w32.DialogResult(dlg); ok {
		return []string{p}, nil
	}
	return nil, ErrCancelled
}

// defaultExt returns "txt" for a filter whose first pattern is "*.txt".
func defaultExt(f Filter) string {
	for _, g := range f.Globs {
		if strings.HasPrefix(g, "*.") && len(g) > 2 && !strings.ContainsAny(g[2:], "*?.") {
			return g[2:]
		}
	}
	return ""
}
