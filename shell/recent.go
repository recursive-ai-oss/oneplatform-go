package shell

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// On a freedesktop.org desktop the recent-documents list is recently-used.xbel
// (Desktop Bookmark Specification), shared by every program of the user.

// osRecent replaces that file where the system keeps the list itself (macOS).
var osRecent interface {
	add(path string) error
	clear() error
}

// ErrInvalidPath is returned for an empty path.
var ErrInvalidPath = errors.New("shell: invalid path")

// maxBookmarks bounds the list; the oldest fall off.
const maxBookmarks = 500

type bookmark struct {
	Href     string `xml:"href,attr"`
	Added    string `xml:"added,attr"`
	Modified string `xml:"modified,attr"`
	Visited  string `xml:"visited,attr"`
	Inner    string `xml:",innerxml"`
}

var recentMu sync.Mutex

func recentFile() (string, error) {
	if err := requireDesktopEntries("Recent documents"); err != nil {
		return "", err
	}
	dir, err := dataHome()
	return filepath.Join(dir, "recently-used.xbel"), err
}

func parseBookmarks(data []byte) ([]bookmark, error) {
	if len(data) == 0 {
		return nil, nil
	}
	var doc struct {
		XMLName   xml.Name   `xml:"xbel"`
		Bookmarks []bookmark `xml:"bookmark"`
	}
	if err := xml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("shell: the recent-documents list is damaged: %w", err)
	}
	return doc.Bookmarks, nil
}

func formatBookmarks(list []bookmark) []byte {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n" +
		`<xbel version="1.0" xmlns:bookmark="http://www.freedesktop.org/standards/desktop-bookmarks"` +
		` xmlns:mime="http://www.freedesktop.org/standards/shared-mime-info">` + "\n")
	for _, m := range list {
		fmt.Fprintf(&b, `  <bookmark href="%s" added="%s" modified="%s" visited="%s">%s</bookmark>`+"\n",
			xmlText(m.Href), xmlText(m.Added), xmlText(m.Modified), xmlText(m.Visited), m.Inner)
	}
	b.WriteString("</xbel>\n")
	return []byte(b.String())
}

// application matches one application's element inside a bookmark.
func application(name string) *regexp.Regexp {
	return regexp.MustCompile(`\s*<bookmark:application\s[^>]*\bname="` + regexp.QuoteMeta(xmlText(name)) + `"[^>]*?(/>|>\s*</bookmark:application>)`)
}

func appName(name string) string {
	if name != "" {
		return name
	}
	return filepath.Base(os.Args[0])
}

// AddRecentDocument notes a file the user opened or saved in the desktop's
// recent-documents list, under the application's name (empty is the program's
// file name). An empty mimeType is guessed from the extension. A missing file
// is an error matching [fs.ErrNotExist].
//
// On macOS the list is the running application's own: app and mimeType are not
// used, and the call needs the main run loop (the main goroutine, or an App
// that pumps).
//
// On Windows the file goes into the Recent folder and the program's taskbar
// jump list (SHAddToRecentDocs); app and mimeType are not used.
func AddRecentDocument(path, mimeType, app string) error {
	if path == "" {
		return ErrInvalidPath
	}
	var list string
	if osRecent == nil {
		var err error
		if list, err = recentFile(); err != nil {
			return err
		}
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if _, err := os.Stat(abs); err != nil {
		return err
	}
	if osRecent != nil {
		return osRecent.add(abs)
	}
	if mimeType == "" {
		mimeType, _, _ = strings.Cut(mime.TypeByExtension(filepath.Ext(abs)), ";")
		if mimeType == "" {
			mimeType = "application/octet-stream"
		}
	}
	app = appName(app)
	return editRecent(list, func(marks []bookmark) []bookmark {
		href := (&url.URL{Scheme: "file", Path: abs}).String()
		now := time.Now().UTC().Format("2006-01-02T15:04:05.000000Z")
		entry := `\n          <bookmark:application name="` + xmlText(app) + `" exec="` + xmlText("'"+app+"' %u") +
			`" modified="` + now + `" count="1"/>`
		i := slices.IndexFunc(marks, func(m bookmark) bool { return m.Href == href })
		if i >= 0 && strings.Contains(marks[i].Inner, "</bookmark:applications>") {
			m := marks[i]
			m.Inner = application(app).ReplaceAllLiteralString(m.Inner, "")
			m.Inner = strings.Replace(m.Inner, "</bookmark:applications>", entry+"</bookmark:applications>", 1)
			m.Modified, m.Visited = now, now
			marks[i] = m
			return marks
		}
		if i >= 0 {
			marks = slices.Delete(marks, i, i+1)
		}
		marks = append(marks, bookmark{Href: href, Added: now, Modified: now, Visited: now, Inner: "\n    <info>\n" +
			`      <metadata owner="http://freedesktop.org">` + "\n" +
			`        <mime:mime-type type="` + xmlText(mimeType) + `"/>` + "\n" +
			"        <bookmark:applications>" + entry + "</bookmark:applications>\n      </metadata>\n    </info>\n  "})
		return marks[max(0, len(marks)-maxBookmarks):]
	})
}

// ClearRecentDocuments removes the application's mark from the recent
// documents; entries other programs also used stay. On macOS it empties the
// running application's list, whatever app is. On Windows it removes the
// recent shortcuts of the files this program added, and the program's jump
// list destinations, again whatever app is.
func ClearRecentDocuments(app string) error {
	if osRecent != nil {
		return osRecent.clear()
	}
	list, err := recentFile()
	if err != nil {
		return err
	}
	if _, err := os.Stat(list); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	re := application(appName(app))
	return editRecent(list, func(marks []bookmark) []bookmark {
		out := marks[:0]
		for _, m := range marks {
			had := re.MatchString(m.Inner)
			m.Inner = re.ReplaceAllLiteralString(m.Inner, "")
			if !had || strings.Contains(m.Inner, "<bookmark:application ") {
				out = append(out, m)
			}
		}
		return out
	})
}

func editRecent(path string, edit func([]bookmark) []bookmark) error {
	recentMu.Lock()
	defer recentMu.Unlock()
	data, err := readBounded(path)
	if err != nil {
		return err
	}
	marks, err := parseBookmarks(data)
	if err != nil {
		return err
	}
	return writeAtomic(path, formatBookmarks(edit(marks)), 0o600)
}
