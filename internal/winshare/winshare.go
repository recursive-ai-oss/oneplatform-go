// Package winshare holds the parts of showing the Windows share interface that
// need no Windows, and the way package share reaches a window's thread.
package winshare

import (
	"context"
	"crypto/sha1"
	"encoding/binary"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// GUID is an interface identifier in the layout of the GUID structure.
type GUID struct {
	D1     uint32
	D2, D3 uint16
	D4     [8]byte
}

// pinterfaceNamespace is the namespace of the identifiers of parameterised
// Windows Runtime interfaces, in network byte order.
var pinterfaceNamespace = [16]byte{0x11, 0xf4, 0x7a, 0xd5, 0x7b, 0x73, 0x42, 0xc0, 0xab, 0xae, 0x87, 0x8b, 0x1e, 0x16, 0xad, 0xee}

// ParameterizedIID works out the identifier of a parameterised interface from
// its type signature, a version 5 UUID
// (https://learn.microsoft.com/uwp/winrt-cref/winrt-type-system, "Guid
// generation for parameterized types").
func ParameterizedIID(signature string) GUID {
	h := sha1.Sum(append(pinterfaceNamespace[:], signature...))
	h[6] = h[6]&0x0f | 0x50
	h[8] = h[8]&0x3f | 0x80
	return GUID{binary.BigEndian.Uint32(h[0:]), binary.BigEndian.Uint16(h[4:]), binary.BigEndian.Uint16(h[6:]), [8]byte(h[8:16])}
}

// maxName bounds a shared file's name, in bytes.
const maxName = 200

// FileNames turns the names the receiver should see into names Windows can
// store side by side in one folder
// (https://learn.microsoft.com/windows/win32/fileio/naming-a-file).
func FileNames(names []string) []string {
	out := make([]string, len(names))
	taken := map[string]bool{}
	for i, n := range names {
		n = strings.Map(func(r rune) rune {
			if r < 0x20 || strings.ContainsRune(`<>:"|?*`, r) {
				return '_'
			}
			return r
		}, path.Base(strings.ReplaceAll(n, `\`, "/")))
		ext := path.Ext(n)
		if len(ext) > 32 {
			ext = ""
		}
		stem := strings.TrimRightFunc(clip(n[:len(n)-len(ext)], maxName-len(ext)), func(r rune) bool { return r == '.' || unicode.IsSpace(r) })
		ext = strings.TrimRight(ext, ". ")
		if stem == "" || stem == "/" {
			stem = "file"
		}
		if reserved(stem) {
			stem = "_" + stem
		}
		name := stem + ext
		for k := 2; taken[strings.ToLower(name)]; k++ {
			name = stem + " (" + strconv.Itoa(k) + ")" + ext
		}
		taken[strings.ToLower(name)] = true
		out[i] = name
	}
	return out
}

// reserved reports a device name, which no file may have with any extension.
func reserved(stem string) bool {
	s, _, _ := strings.Cut(strings.ToUpper(stem), ".")
	s = strings.TrimRight(s, " ")
	switch s {
	case "CON", "PRN", "AUX", "NUL":
		return true
	}
	return len(s) == 4 && (s[:3] == "COM" || s[:3] == "LPT") && s[3] >= '0' && s[3] <= '9'
}

// clip cuts s to at most n bytes at a rune boundary.
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// The signatures of the TypedEventHandler instances the share interface calls,
// from which their identifiers come. Runtime class and interface identifiers
// are those of windows.applicationmodel.datatransfer.h.
const (
	handlerOf    = "pinterface({9de1c534-6ae1-11e0-84e1-18a905bcc53f};"
	managerClass = "rc(Windows.ApplicationModel.DataTransfer.DataTransferManager;{a5caee9b-8708-49d1-8d36-67d25a8da00c})"
	packageClass = "rc(Windows.ApplicationModel.DataTransfer.DataPackage;{61ebf5c7-efea-4346-9554-981d7e198ffe})"

	// DataTransferManager.DataRequested.
	SigRequested = handlerOf + managerClass +
		";rc(Windows.ApplicationModel.DataTransfer.DataRequestedEventArgs;{cb8ba807-6ac5-43c9-8ac5-9ba232163182}))"
	// DataTransferManager.TargetApplicationChosen.
	SigChosen = handlerOf + managerClass +
		";rc(Windows.ApplicationModel.DataTransfer.TargetApplicationChosenEventArgs;{ca6fb8ac-2987-4ee3-9c54-d8afbcb86c1d}))"
	// DataPackage.ShareCompleted.
	SigCompleted = handlerOf + packageClass +
		";rc(Windows.ApplicationModel.DataTransfer.ShareCompletedEventArgs;{4574c442-f913-4f60-9df7-cc4060ab1916}))"
	// DataPackage.ShareCanceled.
	SigCanceled = handlerOf + packageClass + ";cinterface(IInspectable))"
)

// Outcome is how a share interface ended.
type Outcome uint8

// The outcomes.
const (
	// Open: it has not ended.
	Open Outcome = iota
	// Chosen: the person chose a target.
	Chosen
	// Dismissed: it was closed without a choice.
	Dismissed
	// Missing: it never appeared.
	Missing
)

const (
	appearWithin = 10 * time.Second
	// A window in front for this long is the share interface; less may be
	// something passing by.
	heldFor = 500 * time.Millisecond
	// How long it must look closed, so that the word of a choice, which may
	// come after the interface has gone, is heard first.
	settle = 2 * time.Second
)

// Desktop is what a [Watch] sees of the screen at one moment.
type Desktop struct {
	// Front is the foreground window, 0 for none.
	Front uintptr
	// Ours says Front is a window of the program.
	Ours bool
}

// Watch notices a share interface closing when Windows does not say so. It
// takes two things as proof: a window of the program is in front again, or the
// window that came to the front as the interface opened is no longer on screen.
type Watch struct {
	before            uintptr
	up                func(uintptr) bool
	start, gone, held time.Time
	next, sheet       uintptr
	appeared          bool
}

// NewWatch starts watching at the time the interface was asked for. before is
// the window then in front, and up reports whether a window is still on screen.
func NewWatch(now time.Time, before uintptr, up func(uintptr) bool) *Watch {
	return &Watch{start: now, before: before, up: up}
}

// Step is told, again and again, what is in front.
func (w *Watch) Step(now time.Time, d Desktop) Outcome {
	other := d.Front != 0 && !d.Ours && d.Front != w.before
	switch {
	case !other:
		w.next = 0
	case d.Front != w.next:
		w.next, w.held = d.Front, now
	case w.sheet == 0 && now.Sub(w.held) >= heldFor:
		w.sheet = d.Front
	}
	w.appeared = w.appeared || other
	if !w.appeared {
		if now.Sub(w.start) >= appearWithin {
			return Missing
		}
		return Open
	}
	switch {
	case !d.Ours && (w.sheet == 0 || w.up(w.sheet)):
		w.gone = time.Time{}
	case w.gone.IsZero():
		w.gone = now
	case now.Sub(w.gone) >= settle:
		return Dismissed
	}
	return Open
}

// Signals are what Windows says about one share.
type Signals struct {
	// Chosen hears of a target chosen or a share completed.
	Chosen <-chan struct{}
	// Canceled hears of a share Windows calls canceled.
	Canceled <-chan struct{}
	// Filled hears how handing over the content went.
	Filled <-chan error
}

// Wait returns how the interface ended, looking at the desktop on every tick.
// A choice that has been heard of wins over every other ending. The error is
// that of handing over the content, or of ctx.
func (w *Watch) Wait(ctx context.Context, s Signals, tick <-chan time.Time, look func() Desktop) (Outcome, error) {
	end := func(o Outcome, err error) (Outcome, error) {
		select {
		case <-s.Chosen:
			return Chosen, nil
		default:
			return o, err
		}
	}
	for {
		select {
		case <-s.Chosen:
			return Chosen, nil
		case <-s.Canceled:
			return end(Dismissed, nil)
		case err := <-s.Filled:
			if err != nil {
				return end(Open, err)
			}
		case <-ctx.Done():
			return end(Open, ctx.Err())
		case now := <-tick:
			if o := w.Step(now, look()); o != Open {
				return end(o, nil)
			}
		}
	}
}
