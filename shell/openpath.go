package shell

import (
	"context"
	"net/url"
	"os"
	"path/filepath"

	"recursiveai.org/go/oneplatform/dbus"
)

// OpenPath opens a file or folder in the program the user chose for it,
// through the OpenURI portal, and waits for the portal's answer. A missing path
// is an error matching [io/fs.ErrNotExist]; the user dismissing the program
// chooser is [ErrCanceled]; a session without the portal is an
// [*UnavailableError].
func (d *Desktop) OpenPath(ctx context.Context, path string) error {
	if path == "" {
		return ErrInvalidPath
	}
	if d.native != nil {
		return d.native.OpenPath(ctx, path)
	}
	if st, err := os.Stat(path); err != nil {
		return err
	} else if st.IsDir() {
		// A folder opens in the file manager where one answers.
		abs, err := filepath.Abs(path)
		if err != nil {
			return err
		}
		if d.showInFileManager(ctx, "ShowFolders", abs) == nil {
			return nil
		}
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	r, err := d.portalRequest(ctx, openURIIface, "OpenFile", nil, "", f)
	if err != nil {
		return unavailable(err, openURIIface, portalService, "an OpenURI portal")
	}
	return responseError(openURIIface, r.Code)
}

// RevealPath shows a file selected in the file manager: through the file
// manager's FileManager1.ShowItems where one answers, else the OpenURI
// portal's OpenDirectory. A missing path is an error matching
// [io/fs.ErrNotExist].
func (d *Desktop) RevealPath(ctx context.Context, path string) error {
	if path == "" {
		return ErrInvalidPath
	}
	if d.native != nil {
		return d.native.RevealPath(ctx, path)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if _, err := os.Stat(abs); err != nil {
		return err
	}
	if d.showInFileManager(ctx, "ShowItems", abs) == nil {
		return nil
	}
	f, err := os.Open(abs)
	if err != nil {
		return err
	}
	defer f.Close()
	d.conn.RegisterPortalApp(ctx)
	call := dbus.NewMethodCall(portalService, portalPath, openURIIface, "OpenDirectory")
	call.Body = []any{"", call.AddFile(f), map[string]dbus.Variant{}}
	_, err = d.conn.Call(ctx, call)
	return unavailable(err, openURIIface, portalService, "an OpenURI portal")
}

func (d *Desktop) showInFileManager(ctx context.Context, method, abs string) error {
	uri := (&url.URL{Scheme: "file", Path: abs}).String()
	_, err := d.conn.Object("org.freedesktop.FileManager1", "/org/freedesktop/FileManager1").
		Call(ctx, "org.freedesktop.FileManager1."+method, []string{uri}, "")
	return err
}
