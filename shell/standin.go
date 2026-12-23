package shell

import (
	"context"
	"errors"
	"fmt"
	"image"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"recursiveai.org/go/oneplatform/menu"
)

// StandIn is a desktop that exists only in the program's memory, for apps that
// run without one (headless) and for tests. A [Desktop] opened with
// [WithStandIn] reaches no bus and no system service: its tray icons and
// notifications are kept here, its file dialogs wait to be answered here, its
// hotkeys are pressed here and what it was asked to open is only recorded.
//
// The zero value is not usable; call [NewStandIn]. Its methods may be used
// from any goroutine.
type StandIn struct {
	mu      sync.Mutex
	notes   []Notification // oldest first
	dialogs []*standDialog // oldest first
	opened  []Opening
	views   []*standDesktop
}

// NewStandIn returns an empty stand-in desktop.
func NewStandIn() *StandIn { return &StandIn{} }

// WithStandIn makes [Open] serve the Desktop from s. Other options that name a
// bus are ignored.
func WithStandIn(s *StandIn) Option { return func(c *config) { c.standIn = s } }

// DialogKind says which file dialog is waiting.
type DialogKind uint8

// The kinds of file dialog.
const (
	DialogOpenFile DialogKind = iota + 1
	DialogOpenFolder
	DialogSaveFile
)

// String returns "open-files", "open-folder" or "save".
func (k DialogKind) String() string {
	switch k {
	case DialogOpenFile:
		return "open-files"
	case DialogOpenFolder:
		return "open-folder"
	case DialogSaveFile:
		return "save"
	}
	return ""
}

// PendingDialog is a file dialog a program is waiting on.
type PendingDialog struct {
	// Kind is which dialog; Dialog is what the program asked for.
	Kind   DialogKind
	Dialog FileDialog
}

// Opening is something a program asked the desktop to open.
type Opening struct {
	// Action is "url", "open" (a file or folder) or "reveal".
	Action string
	// Target is the address, or the full path.
	Target string
}

// Errors of answering a stand-in's dialogs.
var (
	// ErrNoDialog means no dialog waits at that index.
	ErrNoDialog = errors.New("shell: no dialog is waiting")
	// ErrBadAnswer means the paths are not an answer the dialog could give;
	// it stays open.
	ErrBadAnswer = errors.New("shell: the paths do not answer the dialog")
)

const standInLimit = 1000 // kept notifications and open requests

type standDialog struct {
	PendingDialog
	owner  *standDesktop
	answer chan FileSelection // nil paths: cancelled
}

// Dialogs lists the file dialogs waiting, oldest first.
func (s *StandIn) Dialogs() []PendingDialog {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]PendingDialog, len(s.dialogs))
	for i, d := range s.dialogs {
		out[i] = d.PendingDialog
	}
	return out
}

// AnswerDialog chooses paths in the dialog at index (0 is the oldest): existing
// files or folders as the dialog asks, one unless it allows several, and for a
// save dialog a file name in an existing folder.
func (s *StandIn) AnswerDialog(index int, paths ...string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if index < 0 || index >= len(s.dialogs) {
		return ErrNoDialog
	}
	d := s.dialogs[index]
	if len(paths) == 0 || len(paths) > 1 && (d.Kind == DialogSaveFile || !d.Dialog.Multiple) {
		return fmt.Errorf("%w: %d paths", ErrBadAnswer, len(paths))
	}
	var sel FileSelection
	for _, p := range paths {
		abs, err := filepath.Abs(p)
		if p == "" || err != nil {
			return fmt.Errorf("%w: %q", ErrBadAnswer, p)
		}
		st, err := os.Stat(abs)
		switch d.Kind {
		case DialogOpenFile:
			if err != nil || st.IsDir() {
				return fmt.Errorf("%w: %s is not a file", ErrBadAnswer, abs)
			}
		case DialogOpenFolder:
			if err != nil || !st.IsDir() {
				return fmt.Errorf("%w: %s is not a folder", ErrBadAnswer, abs)
			}
		case DialogSaveFile:
			parent, perr := os.Stat(filepath.Dir(abs))
			if perr != nil || !parent.IsDir() || err == nil && st.IsDir() {
				return fmt.Errorf("%w: %s cannot be saved to", ErrBadAnswer, abs)
			}
		}
		sel.Paths = append(sel.Paths, abs)
		sel.URIs = append(sel.URIs, (&url.URL{Scheme: "file", Path: filepath.ToSlash(abs)}).String())
	}
	s.dialogs = slices.Delete(s.dialogs, index, index+1)
	d.answer <- sel
	return nil
}

// CancelDialog closes the dialog at index as the user would; its call returns
// [ErrCanceled].
func (s *StandIn) CancelDialog(index int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if index < 0 || index >= len(s.dialogs) {
		return ErrNoDialog
	}
	d := s.dialogs[index]
	s.dialogs = slices.Delete(s.dialogs, index, index+1)
	d.answer <- FileSelection{}
	return nil
}

// Notifications lists the notifications shown and not yet closed, oldest first.
func (s *StandIn) Notifications() []Notification {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.notes)
}

// ClickNotification clicks notification id, or its button with the action ID
// action when that is not empty, and closes it as a desktop does. It reports
// false for a notification or button that is not there.
func (s *StandIn) ClickNotification(id, action string) bool {
	return s.end(id, func(n Notification) (NotificationEvent, bool) {
		if action == "" {
			return NotificationEvent{ID: id, Action: n.DefaultAction}, true
		}
		ok := slices.ContainsFunc(n.Actions, func(a NotificationAction) bool { return a.ID == action })
		return NotificationEvent{ID: id, Action: action}, ok
	})
}

// DismissNotification closes notification id as the user would.
func (s *StandIn) DismissNotification(id string) bool {
	return s.end(id, func(Notification) (NotificationEvent, bool) {
		return NotificationEvent{ID: id, Closed: true, Reason: CloseDismissed}, true
	})
}

func (s *StandIn) end(id string, ev func(Notification) (NotificationEvent, bool)) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.notes, func(n Notification) bool { return n.ID == id })
	if i < 0 {
		return false
	}
	e, ok := ev(s.notes[i])
	if !ok {
		return false
	}
	s.notes = slices.Delete(s.notes, i, i+1)
	for _, v := range s.views {
		v.events.push(e)
	}
	return true
}

// Opened lists what the program asked to open, oldest first.
func (s *StandIn) Opened() []Opening {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.opened)
}

// ClearOpened empties the list of [StandIn.Opened].
func (s *StandIn) ClearOpened() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.opened = nil
}

func (s *StandIn) record(action, target string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.opened) >= standInLimit {
		s.opened = slices.Delete(s.opened, 0, 1)
	}
	s.opened = append(s.opened, Opening{action, target})
	return nil
}

// standDesktop is one Desktop's view of a stand-in.
type standDesktop struct {
	s      *StandIn
	events *queue[NotificationEvent]
	done   chan struct{} // closed with the Desktop
	once   sync.Once
	keys   map[string]func(ShortcutEvent) // under s.mu
}

func (s *StandIn) open() nativeDesktop {
	v := &standDesktop{s: s, events: newQueue[NotificationEvent](), done: make(chan struct{}), keys: map[string]func(ShortcutEvent){}}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.views = append(s.views, v)
	return v
}

func (v *standDesktop) Close() error {
	v.once.Do(func() {
		close(v.done)
		v.s.mu.Lock()
		v.s.views = slices.DeleteFunc(v.s.views, func(x *standDesktop) bool { return x == v })
		v.s.dialogs = slices.DeleteFunc(v.s.dialogs, func(d *standDialog) bool { return d.owner == v })
		clear(v.keys)
		v.s.mu.Unlock()
		v.events.close()
	})
	return nil
}

func (v *standDesktop) Notify(_ context.Context, n Notification) error {
	if n.ID == "" {
		return fmt.Errorf("shell: notification needs an ID")
	}
	n.Actions = slices.Clone(n.Actions)
	s := v.s
	s.mu.Lock()
	defer s.mu.Unlock()
	s.notes = slices.DeleteFunc(s.notes, func(x Notification) bool { return x.ID == n.ID })
	if len(s.notes) >= standInLimit {
		s.notes = slices.Delete(s.notes, 0, 1)
	}
	s.notes = append(s.notes, n)
	return nil
}

func (v *standDesktop) CloseNotification(_ context.Context, id string) error {
	v.s.mu.Lock()
	defer v.s.mu.Unlock()
	v.s.notes = slices.DeleteFunc(v.s.notes, func(x Notification) bool { return x.ID == id })
	return nil
}

func (v *standDesktop) NotificationEvents() <-chan NotificationEvent { return v.events.out }

func (v *standDesktop) dialog(ctx context.Context, kind DialogKind, dlg FileDialog) (FileSelection, error) {
	dlg.Filters = slices.Clone(dlg.Filters)
	d := &standDialog{PendingDialog{kind, dlg}, v, make(chan FileSelection, 1)}
	v.s.mu.Lock()
	v.s.dialogs = append(v.s.dialogs, d)
	v.s.mu.Unlock()
	withdraw := func() {
		v.s.mu.Lock()
		defer v.s.mu.Unlock()
		v.s.dialogs = slices.DeleteFunc(v.s.dialogs, func(x *standDialog) bool { return x == d })
	}
	select {
	case sel := <-d.answer:
		if sel.Paths == nil {
			return FileSelection{}, ErrCanceled
		}
		return sel, nil
	case <-ctx.Done():
		withdraw()
		return FileSelection{}, ctx.Err()
	case <-v.done:
		return FileSelection{}, ErrClosed
	}
}

func (v *standDesktop) OpenFile(ctx context.Context, d FileDialog) (FileSelection, error) {
	return v.dialog(ctx, DialogOpenFile, d)
}

func (v *standDesktop) OpenFolder(ctx context.Context, d FileDialog) (FileSelection, error) {
	return v.dialog(ctx, DialogOpenFolder, d)
}

func (v *standDesktop) SaveFile(ctx context.Context, d FileDialog) (FileSelection, error) {
	return v.dialog(ctx, DialogSaveFile, d)
}

func (v *standDesktop) OpenURL(_ context.Context, address string) error {
	if err := ValidateURL(address); err != nil {
		return err
	}
	return v.s.record("url", address)
}

func (v *standDesktop) openPath(action, path string) error {
	if path == "" {
		return ErrInvalidPath
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if _, err := os.Stat(abs); err != nil {
		return err
	}
	return v.s.record(action, abs)
}

func (v *standDesktop) OpenPath(_ context.Context, path string) error {
	return v.openPath("open", path)
}

func (v *standDesktop) RevealPath(_ context.Context, path string) error {
	return v.openPath("reveal", path)
}

func (v *standDesktop) newTray(context.Context, TrayOptions) (nativeTray, error) {
	return &standTray{events: newQueue[TrayEvent]()}, nil
}

func (v *standDesktop) bindShortcuts(_ context.Context, keys []Shortcut, on func(ShortcutEvent)) ([]BoundShortcut, func(), error) {
	v.s.mu.Lock()
	defer v.s.mu.Unlock()
	var bound []BoundShortcut
	for _, k := range keys {
		if _, taken := v.keys[k.ID]; taken || k.ID == "" {
			return nil, nil, fmt.Errorf("shell: shortcut ID %q is empty or bound already", k.ID)
		}
	}
	for _, k := range keys {
		v.keys[k.ID] = on
		bound = append(bound, BoundShortcut{ID: k.ID, Trigger: k.Trigger})
	}
	return bound, func() {
		v.s.mu.Lock()
		defer v.s.mu.Unlock()
		for _, b := range bound {
			delete(v.keys, b.ID)
		}
	}, nil
}

func (v *standDesktop) pressShortcut(id string) bool {
	v.s.mu.Lock()
	on := v.keys[id]
	v.s.mu.Unlock()
	if on == nil {
		return false
	}
	on(ShortcutEvent{ID: id, Pressed: true})
	return true
}

// standTray is a tray icon nobody draws. [Tray] keeps its menu; choosing an
// item is the same walk as on a session bus.
type standTray struct{ events *queue[TrayEvent] }

func (t *standTray) Events() <-chan TrayEvent        { return t.events.out }
func (t *standTray) Update(TrayOptions)              {}
func (t *standTray) SetMenu([]menu.Item)             {}
func (t *standTray) Bounds() (image.Rectangle, bool) { return image.Rectangle{}, false }
func (t *standTray) Close() error                    { t.events.close(); return nil }
func (t *standTray) Choose(...string) bool           { return false } // Tray.Choose walks the menu itself
