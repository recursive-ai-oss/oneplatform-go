package shell_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"recursiveai.org/go/oneplatform/menu"
	"recursiveai.org/go/oneplatform/shell"
)

func TestStandIn(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s := shell.NewStandIn()
	d, err := shell.Open(ctx, shell.WithStandIn(s))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	tray, err := d.NewTray(ctx, shell.TrayOptions{Menu: []menu.Item{{Label: "More", Children: []menu.Item{{ID: "deep", Label: "Deep"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	if tray.Choose("More") || !tray.Choose("More", "Deep") {
		t.Fatal("choose")
	}
	if e := <-tray.Events(); e.ItemID != "deep" {
		t.Fatalf("%+v", e)
	}

	n := shell.Notification{ID: "a", Title: "one", DefaultAction: "open", Actions: []shell.NotificationAction{{ID: "later", Label: "Later"}}}
	if err := d.Notify(ctx, n); err != nil {
		t.Fatal(err)
	}
	n.Title = "two"
	if err := d.Notify(ctx, n); err != nil || len(s.Notifications()) != 1 || s.Notifications()[0].Title != "two" {
		t.Fatal("replace", err, s.Notifications())
	}
	events := d.NotificationEvents()
	if s.ClickNotification("a", "nope") || !s.ClickNotification("a", "") || len(s.Notifications()) != 0 {
		t.Fatal("click")
	}
	if e := <-events; e.Action != "open" || e.Closed {
		t.Fatalf("%+v", e)
	}

	dir := t.TempDir()
	file := filepath.Join(dir, "f")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	type result struct {
		sel shell.FileSelection
		err error
	}
	got := make(chan result)
	show := func(f func(context.Context, shell.FileDialog) (shell.FileSelection, error)) {
		go func() {
			sel, err := f(ctx, shell.FileDialog{Title: "pick"})
			got <- result{sel, err}
		}()
		for len(s.Dialogs()) == 0 && ctx.Err() == nil {
			time.Sleep(time.Millisecond)
		}
	}
	show(d.OpenFile)
	if err := s.AnswerDialog(0, dir); !errors.Is(err, shell.ErrBadAnswer) {
		t.Fatal("a folder answered an open-file dialog", err)
	}
	if err := s.AnswerDialog(0, file, file); !errors.Is(err, shell.ErrBadAnswer) {
		t.Fatal("two files", err)
	}
	if err := s.AnswerDialog(0, file); err != nil {
		t.Fatal(err)
	}
	if r := <-got; r.err != nil || len(r.sel.Paths) != 1 || r.sel.Paths[0] != file {
		t.Fatalf("%+v", r)
	}
	show(d.SaveFile)
	if err := s.CancelDialog(0); err != nil {
		t.Fatal(err)
	}
	if r := <-got; !errors.Is(r.err, shell.ErrCanceled) {
		t.Fatal(r.err)
	}

	if err := d.OpenPath(ctx, filepath.Join(dir, "missing")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	if err := d.RevealPath(ctx, file); err != nil || len(s.Opened()) != 1 || s.Opened()[0] != (shell.Opening{Action: "reveal", Target: file}) {
		t.Fatal(err, s.Opened())
	}

	keys, err := d.NewShortcutSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := keys.Bind(ctx, []shell.Shortcut{{ID: "k", Trigger: "CTRL+k"}}); err != nil {
		t.Fatal(err)
	}
	if !d.PressShortcut("k") || d.PressShortcut("other") {
		t.Fatal("press")
	}
	if e := <-keys.Events(); e.ID != "k" || !e.Pressed {
		t.Fatalf("%+v", e)
	}
	keys.Close()
	if d.PressShortcut("k") {
		t.Fatal("pressed after close")
	}
}
