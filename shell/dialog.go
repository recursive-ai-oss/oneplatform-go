package shell

import (
	"context"
	"net/url"
	"strconv"
	"strings"

	"recursiveai.org/go/oneplatform/dbus"
)

const fileChooserIface = "org.freedesktop.portal.FileChooser"

// FileFilter is one entry of a dialog's file type menu. A file matches the
// filter when it matches any glob pattern or any MIME type.
type FileFilter struct {
	// Name is the label shown to the user, for example "Images".
	Name string
	// Globs are shell-style patterns such as "*.txt".
	Globs []string
	// MIMETypes are media types such as "image/png".
	MIMETypes []string
}

// FileDialog describes an open, save or folder dialog. The zero value is a
// modal single-file open dialog with the portal's default title.
type FileDialog struct {
	// Title is the dialog's title; empty selects "Open" or "Save", the
	// portal requires some title.
	Title string
	// AcceptLabel replaces the text of the accept button.
	AcceptLabel string
	// ParentWindow identifies the window the dialog belongs to, in the
	// portal's form (Parent window identifiers): "x11:<hex window id>" or
	// "wayland:<xdg-foreign exported handle>". Empty means no parent.
	ParentWindow string
	// Modeless makes the dialog non-modal; dialogs are modal by default.
	Modeless bool
	// Multiple lets the user choose more than one entry (open and folder
	// dialogs).
	Multiple bool
	// StartDir is the folder the dialog opens in.
	StartDir string
	// FileName is the suggested name in a save dialog.
	FileName string
	// Filters are the file types offered, in order.
	Filters []FileFilter
	// CurrentFilter is the index into Filters selected at first, or -1 for
	// none. It is only sent when it names a filter.
	CurrentFilter int
}

// Selection is what a dialog returned.
type Selection struct {
	// URIs are the file: URIs the portal answered, in order.
	URIs []string
	// Paths are the URIs decoded to file system paths (percent escapes
	// resolved); entries that are not file: URIs are left out.
	Paths []string
}

// OpenFile shows a file open dialog and returns the chosen files. It returns
// [ErrCancelled] when the user dismissed the dialog. The call blocks until
// the user answers or ctx ends.
func (d *Desktop) OpenFile(ctx context.Context, dlg FileDialog) (Selection, error) {
	return d.chooser(ctx, "OpenFile", dlg, false)
}

// OpenFolder shows a dialog that chooses folders rather than files.
func (d *Desktop) OpenFolder(ctx context.Context, dlg FileDialog) (Selection, error) {
	return d.chooser(ctx, "OpenFile", dlg, true)
}

// SaveFile shows a save dialog; FileName and StartDir preset the name and the
// folder. The selection holds the one chosen target.
func (d *Desktop) SaveFile(ctx context.Context, dlg FileDialog) (Selection, error) {
	return d.chooser(ctx, "SaveFile", dlg, false)
}

func (d *Desktop) chooser(ctx context.Context, method string, dlg FileDialog, folder bool) (Selection, error) {
	title := dlg.Title
	if title == "" {
		title = "Open"
		if method == "SaveFile" {
			title = "Save"
		}
	}
	opts := map[string]dbus.Variant{"modal": bv(!dlg.Modeless)}
	if method == "OpenFile" {
		opts["multiple"] = bv(dlg.Multiple)
		opts["directory"] = bv(folder)
	}
	if dlg.AcceptLabel != "" {
		opts["accept_label"] = sv(dlg.AcceptLabel)
	}
	if dlg.StartDir != "" {
		opts["current_folder"] = dbus.Variant{Sig: "ay", Value: append([]byte(dlg.StartDir), 0)}
	}
	if method == "SaveFile" && dlg.FileName != "" {
		opts["current_name"] = sv(dlg.FileName)
	}
	if len(dlg.Filters) > 0 && !folder {
		fs := make([]portalFilter, len(dlg.Filters))
		for i, f := range dlg.Filters {
			fs[i] = f.portal()
		}
		opts["filters"] = dbus.Variant{Sig: "a(sa(us))", Value: fs}
		if dlg.CurrentFilter >= 0 && dlg.CurrentFilter < len(fs) {
			opts["current_filter"] = dbus.Variant{Sig: "(sa(us))", Value: fs[dlg.CurrentFilter]}
		}
	}
	res, err := d.portalRequest(ctx, fileChooserIface, method, opts, dlg.ParentWindow, title)
	if err != nil {
		return Selection{}, unavailable(err, fileChooserIface, portalService, "a file chooser portal")
	}
	if err := responseError(fileChooserIface, res.Code); err != nil {
		return Selection{}, err
	}
	var sel Selection
	if v, ok := res.Results["uris"]; ok {
		sel.URIs = stringList(v)
	}
	for _, u := range sel.URIs {
		if p, ok := FileURIPath(u); ok {
			sel.Paths = append(sel.Paths, p)
		}
	}
	return sel, nil
}

type portalFilterRule struct {
	Kind    uint32 // 0 glob, 1 MIME type
	Pattern string
}

type portalFilter struct {
	Name  string
	Rules []portalFilterRule
}

// portal encodes the filter as (sa(us)): glob rules are kind 0, MIME rules
// kind 1 (FileChooser, "Filters").
func (f FileFilter) portal() portalFilter {
	pf := portalFilter{Name: f.Name, Rules: []portalFilterRule{}}
	for _, g := range f.Globs {
		pf.Rules = append(pf.Rules, portalFilterRule{0, g})
	}
	for _, m := range f.MIMETypes {
		pf.Rules = append(pf.Rules, portalFilterRule{1, m})
	}
	return pf
}

// stringList reads an "as" variant.
func stringList(v dbus.Variant) []string {
	var out []string
	switch x := v.Value.(type) {
	case []string:
		return x
	case []any:
		for _, e := range x {
			if s, ok := e.(string); ok {
				out = append(out, s)
			}
		}
	}
	return out
}

// FileURIPath converts a file: URI to a path, decoding percent escapes. It
// reports false for other schemes, a URI naming a remote host, or an
// escape that does not decode.
func FileURIPath(uri string) (string, bool) {
	u, err := url.Parse(uri)
	if err != nil || !strings.EqualFold(u.Scheme, "file") {
		return "", false
	}
	if u.Host != "" && u.Host != "localhost" {
		return "", false
	}
	if u.Path == "" {
		return "", false
	}
	return u.Path, true
}

// ParentX11 returns the portal's parent window identifier for an X11 window
// ("x11:" and the window id in hexadecimal), for [FileDialog.ParentWindow]
// and [ScreenshotOptions.ParentWindow].
func ParentX11(window uint64) string { return "x11:" + strconv.FormatUint(window, 16) }

// ParentWayland returns the portal's parent window identifier for a Wayland
// toplevel: "wayland:" and the handle the window exported through
// xdg-foreign (zxdg_exported_v2.handle).
func ParentWayland(handle string) string { return "wayland:" + handle }
