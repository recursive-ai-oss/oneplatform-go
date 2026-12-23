//go:build windows

package share

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
	"recursiveai.org/go/oneplatform/internal/winshare"
)

// What the interface would be handed, put into a real data package and asked
// for back. Nothing is shown.
func TestDataPackageTakesTheContent(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w32.InitShareThread()
	note, err := FileFromBytes("note.txt", "text/plain", []byte("hello"))
	if err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(t.TempDir(), "other.bin")
	if err := os.WriteFile(other, []byte{1, 2, 3}, 0o600); err != nil {
		t.Fatal(err)
	}
	fromPath, err := FileFromPath(other, "application/octet-stream", "note.txt")
	if err != nil {
		t.Fatal(err)
	}
	dir, err := stage([]File{note, fromPath})
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	if b, err := os.ReadFile(filepath.Join(dir, "note (2).txt")); err != nil || len(b) != 3 {
		t.Fatalf("the second file: %v, %v", b, err)
	}
	items, err := w32.StorageItems(context.Background(), dir, iid(sigItems))
	if err != nil {
		t.Fatal(err)
	}
	defer w32.Release(items)
	pkg, err := w32.NewDataPackage()
	if err != nil {
		t.Fatal(err)
	}
	defer w32.Release(pkg)
	// The package takes the handlers of its events, so their identifiers and
	// method slots are right. ShareCanceled needs Windows 10 2004.
	nothing := func() {}
	if err := w32.ListenDataPackage(pkg, w32.ShareEvents{
		CompletedIID: iid(winshare.SigCompleted), CanceledIID: iid(winshare.SigCanceled),
		Chosen: nothing, Canceled: nothing,
	}); err != nil {
		t.Errorf("listening: %v", err)
	}
	err = w32.FillDataPackage(pkg, w32.ShareContent{Title: "t", Text: "words", URL: "https://example.com/a", Items: items})
	if err != nil {
		t.Fatal(err)
	}
	// StandardDataFormats.Text, .WebLink and .StorageItems.
	for _, format := range []string{"Text", "UniformResourceLocatorW", "Shell IDList Array"} {
		if has, err := w32.PackageHas(pkg, format); err != nil || !has {
			t.Errorf("%s: %v, %v", format, has, err)
		}
	}
}

func TestShareNeedsAWindow(t *testing.T) {
	if _, err := Share(context.Background(), Request{Text: "x"}); !errors.Is(err, ErrUnavailable) {
		t.Errorf("with no window: %v", err)
	}
}
