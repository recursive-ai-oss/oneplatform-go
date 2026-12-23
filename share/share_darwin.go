//go:build darwin && !ios && (amd64 || arm64)

package share

// NSSharingServicePicker
// (https://developer.apple.com/documentation/appkit/nssharingservicepicker).
// It and its delegate belong to the main thread.

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
	"recursiveai.org/go/oneplatform/internal/macmain"
)

// mainWait is how long a call waits for the main thread's run loop.
const mainWait = 5 * time.Second

var (
	// one is held while a picker is open.
	one sync.Mutex
	// staged is the folder of the last share's files. A service may read them
	// after the choice, so they stay until the next share. Guarded by one.
	staged string

	// Main thread only: the last picker, which the chosen service may still
	// use, its delegate and where the answer goes.
	picker, delegate ns.ID
	answer           chan Status
)

// system shows the services menu over a window of the program and waits for
// the person.
func system(ctx context.Context, r Request) (Status, error) {
	if !one.TryLock() {
		return 0, &UnavailableError{Reason: "the share interface is already open"}
	}
	defer one.Unlock()
	if err := ns.Load(); err != nil {
		return 0, &UnavailableError{Reason: err.Error()}
	}
	if staged != "" {
		os.RemoveAll(staged)
		staged = ""
	}
	var files []string
	if len(r.Files) > 0 {
		dir, err := os.MkdirTemp("", "share-")
		if err != nil {
			return 0, err
		}
		staged = dir
		if files, err = stage(dir, r.Files); err != nil {
			return 0, err
		}
	}

	onMainThread := ns.IsMainThread()
	result := make(chan Status, 1)
	var failed error
	open, cancel := context.WithTimeout(ctx, mainWait)
	defer cancel()
	// A system that tracks the menu inside the call that opens it must still
	// let ctx end it, so the closing is arranged first.
	stop := context.AfterFunc(ctx, closePicker)
	defer stop()
	if err := macmain.OnMain(open, func() { failed = show(r, files, result) }); err != nil {
		return 0, fmt.Errorf("share: the main thread did not answer: %w", err)
	}
	if failed != nil {
		return 0, failed
	}
	for {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		select {
		case s := <-result:
			// A menu closed because ctx ended says nothing about the person.
			if err := ctx.Err(); err != nil {
				return 0, err
			}
			return s, nil
		case <-ctx.Done():
		default:
			if onMainThread {
				turnLoop()
			} else {
				time.Sleep(10 * time.Millisecond)
			}
		}
	}
}

// stage writes the files under the names the receiver is to see, each in a
// folder of its own so that equal names do not meet.
func stage(dir string, files []File) ([]string, error) {
	out := make([]string, len(files))
	for i, f := range files {
		name := filepath.Base(f.Name)
		if name == "." || name == ".." || name == "/" {
			return nil, fmt.Errorf("%w: file name %q", ErrInvalid, f.Name)
		}
		data := f.Data
		if f.Path != "" {
			in, err := os.Open(f.Path)
			if err != nil {
				return nil, err
			}
			data, err = io.ReadAll(io.LimitReader(in, MaxFileBytes+1))
			in.Close()
			if err != nil {
				return nil, err
			}
			if len(data) > MaxFileBytes {
				return nil, fmt.Errorf("%w: %q is larger than %d bytes", ErrInvalid, name, MaxFileBytes)
			}
		}
		sub := filepath.Join(dir, strconv.Itoa(i))
		if err := os.Mkdir(sub, 0o700); err != nil {
			return nil, err
		}
		out[i] = filepath.Join(sub, name)
		if err := os.WriteFile(out[i], data, 0o600); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// window is the program's window in use: the key one, the main one, else the
// first on screen. Main thread only.
func window() ns.ID {
	app := ns.Constant("NSApp")
	if app == 0 {
		return 0
	}
	for _, which := range []string{"keyWindow", "mainWindow"} {
		if w := ns.ID(ns.Send(app, which)); w != 0 {
			return w
		}
	}
	all := ns.Send(app, "windows")
	for i := range min(ns.Send(all, "count"), 64) {
		if w := ns.ID(ns.Send(all, "objectAtIndex:", i)); ns.Bool(w, "isVisible") && ns.Bool(w, "canBecomeKeyWindow") {
			return w
		}
	}
	return 0
}

// show opens the picker. Main thread only.
func show(r Request, files []string, result chan Status) error {
	win := window()
	if win == 0 {
		return &UnavailableError{Reason: "the share interface needs a window of the program"}
	}
	if delegate == 0 {
		if _, err := ns.NewClass("OnePlatformShareDelegate", "NSObject", []string{"NSSharingServicePickerDelegate"}, []ns.Method{
			{Sel: "sharingServicePicker:didChooseSharingService:", Types: "v@:@@", Do: func(c *ns.Call) {
				s := Completed
				if c.Int(1) == 0 {
					s = Canceled
				}
				select {
				case answer <- s: // a nil channel is never ready
				default:
				}
			}},
		}); err != nil {
			return &UnavailableError{Reason: err.Error()}
		}
		delegate = ns.New("OnePlatformShareDelegate")
	}
	var items []ns.ID
	if r.Text != "" {
		items = append(items, ns.String(r.Text))
	}
	if r.URL != "" {
		u := ns.ID(ns.Send(ns.Class("NSURL"), "URLWithString:", ns.String(r.URL)))
		if u == 0 {
			return fmt.Errorf("%w: the system does not read the address %q", ErrInvalid, r.URL)
		}
		items = append(items, u)
	}
	for _, f := range files {
		items = append(items, ns.ID(ns.Send(ns.Class("NSURL"), "fileURLWithPath:", ns.String(f))))
	}
	ns.Release(picker)
	picker = ns.ID(ns.Send(ns.Send(ns.Class("NSSharingServicePicker"), "alloc"), "initWithItems:", ns.Array(items...)))
	if picker == 0 {
		return &UnavailableError{Reason: "the system has nothing to share this with"}
	}
	answer = result
	ns.Send(picker, "setDelegate:", delegate)
	view := ns.ID(ns.Send(win, "contentView"))
	b := ns.GetRect(view, "bounds")
	// NSMinYEdge: below the middle of the content.
	ns.SendRect(picker, "showRelativeToRect:ofView:preferredEdge:", ns.Rect{X: b.W / 2, Y: b.H / 2, W: 1, H: 1}, view, 1)
	return nil
}

// closePicker takes the menu down without a choice.
func closePicker() {
	ctx, cancel := context.WithTimeout(context.Background(), mainWait)
	defer cancel()
	_ = macmain.OnMain(ctx, func() {
		if picker != 0 && ns.Bool(picker, "respondsToSelector:", ns.Sel("close")) {
			ns.Send(picker, "close")
		}
	})
}

// turnLoop dispatches one AppKit event, waiting briefly for it, so that a
// blocking call made on the main thread keeps the application alive.
func turnLoop() {
	ns.Pool(func() {
		app := ns.Send(ns.Class("NSApplication"), "sharedApplication")
		until := ns.SendF(ns.Class("NSDate"), "dateWithTimeIntervalSinceNow:", nil, 0.02)
		if ev := ns.Send(app, "nextEventMatchingMask:untilDate:inMode:dequeue:", ^uintptr(0), until,
			ns.Constant("NSDefaultRunLoopMode"), 1); ev != 0 {
			ns.Send(app, "sendEvent:", ev)
		}
	})
}
