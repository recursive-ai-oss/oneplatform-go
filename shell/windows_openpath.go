//go:build windows

package shell

import (
	"context"
	"os"
	"path/filepath"

	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

// OpenPath opens a file or folder in the program the user chose for it
// (ShellExecuteExW with the "open" verb). A missing path is an error matching
// [io/fs.ErrNotExist].
func (d *winDesktop) OpenPath(ctx context.Context, path string) error {
	if err := d.live(); err != nil {
		return err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if _, err := os.Stat(abs); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := w32.ShellExecute(abs); err != nil {
		return &UnavailableError{Service: "Windows shell handler for " + abs, Requirement: "a program registered for the file", Err: err}
	}
	return nil
}

// RevealPath opens the folder that holds path.
func (d *winDesktop) RevealPath(ctx context.Context, path string) error {
	if _, err := os.Stat(path); err != nil {
		return err
	}
	return d.OpenPath(ctx, filepath.Dir(path))
}
