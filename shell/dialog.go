package shell

import (
	"context"
	"net/url"
	"runtime"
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
	// Parent is the window the dialog belongs to, which it is modal to where
	// the system can; nil takes [WithParent]'s.
	Parent Parent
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

// FileSelection is what a dialog returned.
type FileSelection struct {
	// URIs are the file: URIs the portal answered, in order.
	URIs []string
	// Paths are the URIs decoded to file system paths (percent escapes
	// resolved); entries that are not file: URIs are left out.
	Paths []string
}

// OpenFile shows a file open dialog and returns the chosen files. It returns
// [ErrCanceled] when the user dismissed the dialog. The call blocks until
// the user answers or ctx ends.
func (d *Desktop) OpenFile(ctx context.Context, dlg FileDialog) (FileSelection, error) {
	if d.native != nil {
		dlg.Parent = d.orDefault(dlg.Parent)
		return d.native.OpenFile(ctx, dlg)
	}
	return d.chooser(ctx, "OpenFile", dlg, false)
}

// OpenFolder shows a dialog that chooses folders rather than files.
func (d *Desktop) OpenFolder(ctx context.Context, dlg FileDialog) (FileSelection, error) {
	if d.native != nil {
		dlg.Parent = d.orDefault(dlg.Parent)
		return d.native.OpenFolder(ctx, dlg)
	}
	return d.chooser(ctx, "OpenFile", dlg, true)
}

// SaveFile shows a save dialog; FileName and StartDir preset the name and the
// folder. The selection holds the one chosen target.
func (d *Desktop) SaveFile(ctx context.Context, dlg FileDialog) (FileSelection, error) {
	if d.native != nil {
		dlg.Parent = d.orDefault(dlg.Parent)
		return d.native.SaveFile(ctx, dlg)
	}
	return d.chooser(ctx, "SaveFile", dlg, false)
}

func (d *Desktop) chooser(ctx context.Context, method string, dlg FileDialog, folder bool) (FileSelection, error) {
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
	parent := parentString(d.orDefault(dlg.Parent))
	res, err := d.portalRequest(ctx, fileChooserIface, method, opts, parent, title)
	if err != nil {
		return FileSelection{}, unavailable(err, fileChooserIface, portalService, "a file chooser portal")
	}
	if err := responseError(fileChooserIface, res.Code); err != nil {
		return FileSelection{}, err
	}
	var sel FileSelection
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
	if p := u.Path; runtime.GOOS == "windows" && len(p) > 2 && p[0] == '/' && p[2] == ':' {
		return p[1:], true // file:///C:/dir names C:/dir (RFC 8089, appendix E.2)
	}
	return u.Path, true
}
