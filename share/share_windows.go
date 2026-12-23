//go:build windows

package share

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
	"recursiveai.org/go/oneplatform/internal/winshare"
)

// The signature of IIterable<IStorageItem>, from which its identifier comes.
const sigItems = "pinterface({faa585ea-6214-4217-afda-7f46de5869b3};{4207a996-ca2f-42f7-bde8-8b10457a7f30})"

func iid(signature string) w32.GUID {
	g := winshare.ParameterizedIID(signature)
	return w32.GUID{Data1: g.D1, Data2: g.D2, Data3: g.D3, Data4: g.D4}
}

var (
	// one is held while an interface is open: a window has one.
	one sync.Mutex
	// staged is the folder of the last share's files. A target may read them
	// after the choice, so they stay until the next share. Guarded by one.
	staged string
)

// system shows the Windows share interface over a window of the program and
// waits for the person.
func system(ctx context.Context, r Request) (Status, error) {
	unavailable := func(format string, args ...any) (Status, error) {
		return 0, &UnavailableError{Reason: fmt.Sprintf(format, args...)}
	}
	if !one.TryLock() {
		return unavailable("the share interface is already open")
	}
	defer one.Unlock()
	hwnd, ok := winshare.Window()
	if !ok {
		return unavailable("the share interface needs a window of the program")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w32.InitShareThread()

	if staged != "" {
		os.RemoveAll(staged)
		staged = ""
	}
	content := w32.ShareContent{Title: title(r), Text: r.Text, URL: r.URL}
	if len(r.Files) > 0 {
		dir, err := stage(r.Files)
		if err != nil {
			return 0, err
		}
		staged = dir
		items, err := w32.StorageItems(ctx, dir, iid(sigItems))
		if err != nil {
			if ctx.Err() != nil {
				return 0, ctx.Err()
			}
			return unavailable("the files cannot be handed to the share interface: %v", err)
		}
		content.Items = items
	}

	shown := make(chan error, 1)
	filled := make(chan error, 1)
	chosen := make(chan struct{}, 1)
	canceled := make(chan struct{}, 1)
	signal := func(c chan struct{}) func() {
		return func() {
			select {
			case c <- struct{}{}:
			default:
			}
		}
	}
	events := w32.ShareEvents{
		RequestedIID: iid(winshare.SigRequested),
		ChosenIID:    iid(winshare.SigChosen),
		CompletedIID: iid(winshare.SigCompleted),
		CanceledIID:  iid(winshare.SigCanceled),
		Filled: func(err error) {
			select {
			case filled <- err:
			default:
			}
		},
		Chosen:   signal(chosen),
		Canceled: signal(canceled),
	}
	var ui *w32.ShareUI // the window's thread only
	var before uintptr  // written before shown is sent
	// The window's thread may ask for the items until the handlers are gone, so
	// they are let go there, after that.
	release := func() {
		if content.Items != 0 {
			w32.Release(content.Items)
		}
	}
	if !winshare.Post(hwnd, func() {
		if !w32.OleInitialize() {
			shown <- fmt.Errorf("no COM apartment")
			return
		}
		before = w32.GetForegroundWindow()
		var err error
		ui, err = w32.ShowShareUI(hwnd, content, events)
		shown <- err
	}) {
		release()
		return unavailable("the window is gone")
	}
	// Queued behind the work above, so it sees what that made.
	defer winshare.Post(hwnd, func() {
		if ui != nil {
			ui.Close()
		}
		release()
	})

	select {
	case err := <-shown:
		if err != nil {
			return unavailable("Windows would not show the share interface: %v", err)
		}
	case <-ctx.Done():
		return 0, ctx.Err()
	case <-time.After(10 * time.Second):
		return unavailable("the window does not answer")
	}
	// A window on another virtual desktop is cloaked, and so is the interface
	// over it: that is not a closed interface.
	up := func(h uintptr) bool {
		return w32.IsWindow(h) && w32.IsWindowVisible(h) && (!w32.IsCloaked(h) || w32.IsCloaked(hwnd))
	}
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	outcome, err := winshare.NewWatch(time.Now(), before, up).Wait(ctx,
		winshare.Signals{Chosen: chosen, Canceled: canceled, Filled: filled}, tick.C,
		func() winshare.Desktop {
			front := w32.GetForegroundWindow()
			return winshare.Desktop{Front: front, Ours: winshare.Named(front)}
		})
	switch {
	case outcome == winshare.Chosen:
		return Completed, nil
	case err != nil && ctx.Err() != nil:
		return 0, ctx.Err()
	case err != nil:
		return unavailable("the share interface did not take the content: %v", err)
	case outcome == winshare.Missing:
		return unavailable("the share interface did not appear; the window must be the one in use")
	}
	return Canceled, nil
}

// title heads the interface, which does not open without one.
func title(r Request) string {
	for _, s := range []string{r.Title, r.URL, r.Text} {
		if s, _, _ = strings.Cut(strings.TrimSpace(s), "\n"); s != "" {
			if c := []rune(s); len(c) > 100 {
				s = string(c[:100])
			}
			return s
		}
	}
	if len(r.Files) > 0 {
		return r.Files[0].Name
	}
	return "Share"
}

// stage writes the files into a folder of their own, under the names the
// receiver sees.
func stage(files []File) (dir string, err error) {
	dir, err = os.MkdirTemp("", "share-")
	if err != nil {
		return "", err
	}
	names := make([]string, len(files))
	for i, f := range files {
		names[i] = f.Name
	}
	for i, name := range winshare.FileNames(names) {
		if err := write(filepath.Join(dir, name), files[i]); err != nil {
			os.RemoveAll(dir)
			return "", err
		}
	}
	return dir, nil
}

func write(to string, f File) error {
	if f.Path == "" {
		return os.WriteFile(to, f.Data, 0o600)
	}
	in, err := os.Open(f.Path)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	// The file may have grown since it was looked at.
	n, err := io.Copy(out, io.LimitReader(in, MaxFileBytes+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > MaxFileBytes {
		err = fmt.Errorf("%w: %q is larger than %d bytes", ErrInvalid, f.Name, MaxFileBytes)
	}
	return err
}
