package shell

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"recursiveai.org/go/oneplatform/internal/applink"
	"recursiveai.org/go/oneplatform/internal/linux/mimedb"
)

// ErrInvalidDocumentType is returned for a registration with no types, or a
// type whose extension or MIME type is not one.
var ErrInvalidDocumentType = errors.New("shell: invalid document type")

// DocumentType is one kind of file a program opens.
type DocumentType struct {
	// Extension is the file name extension, with or without its dot: up to 16
	// letters, digits, '_', '+' or '-'.
	Extension string
	// MIMEType is the type, as text/markdown.
	MIMEType string
	// Description names a type the system does not know, with Defines.
	Description string
	// Defines adds the MIME type to the user's shared MIME-info database.
	Defines bool
}

// osDocuments replaces the desktop entries where the system has its own
// registry of file types (Windows).
var osDocuments interface {
	register(DocumentTypes) error
	unregister(appID string) error
	registered(appID string) (bool, error)
}

// DocumentTypes registers a program as the handler of kinds of file.
type DocumentTypes struct {
	// AppID names the application, as org.example.Notes.
	AppID string
	// Name is shown by the desktop; empty uses AppID.
	Name string
	// Executable is the program to start; empty is the running one. The files
	// follow Args, as file: URLs.
	Executable string
	Args       []string
	Types      []DocumentType
}

func mimeToken(s string) bool {
	return s != "" && len(s) <= 127 && !strings.ContainsFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("!#$&^_.+-", r))
	})
}

func (t DocumentType) check() (ext string, err error) {
	ext = strings.TrimPrefix(t.Extension, ".")
	if len(ext) == 0 || len(ext) > 16 || !mimeToken(ext) || strings.ContainsAny(ext, ".!#$&^") {
		return "", fmt.Errorf("%w: extension %q", ErrInvalidDocumentType, t.Extension)
	}
	major, minor, ok := strings.Cut(t.MIMEType, "/")
	if !ok || !mimeToken(major) || !mimeToken(minor) {
		return "", fmt.Errorf("%w: MIME type %q", ErrInvalidDocumentType, t.MIMEType)
	}
	return ext, nil
}

func (r DocumentTypes) check() error {
	if err := checkAppID(r.AppID); err != nil {
		return err
	}
	if len(r.Types) == 0 || len(r.Types) > 256 {
		return fmt.Errorf("%w: %d types", ErrInvalidDocumentType, len(r.Types))
	}
	for _, t := range r.Types {
		if _, err := t.check(); err != nil {
			return err
		}
	}
	return nil
}

func documentFiles(appID string) (entry, mimeXML, data string, err error) {
	if err := requireDesktopEntries("Document types"); err != nil {
		return "", "", "", err
	}
	if err := checkAppID(appID); err != nil {
		return "", "", "", err
	}
	data, err = dataHome()
	return filepath.Join(data, "applications", appID+".documents.desktop"),
		filepath.Join(data, "mime", "packages", appID+".xml"), data, err
}

// RegisterDocumentTypes makes the program the user's handler for the types
// (Linux: a desktop entry, the defaults in mimeapps.list and, for types with
// Defines, shared MIME-info). A later launch gets file: URLs as arguments.
//
// On Windows it writes the user's Software\Classes: the program appears under
// Open with for each extension and is the default only for an extension that
// has none, until the user chooses another. A later launch gets paths as
// arguments, and MIMEType and Defines change nothing: Windows goes by the
// extension.
//
// macOS takes document types from the application bundle instead: there the
// error is an [*UnavailableError].
func RegisterDocumentTypes(r DocumentTypes) error {
	if osDocuments != nil {
		if err := r.check(); err != nil {
			return err
		}
		return osDocuments.register(r)
	}
	entry, mimeXML, data, err := documentFiles(r.AppID)
	if err != nil {
		return err
	}
	if err := r.check(); err != nil {
		return err
	}
	var types, defined strings.Builder
	defaults := map[string]string{}
	for _, t := range r.Types {
		ext, err := t.check()
		if err != nil {
			return err
		}
		if _, dup := defaults[t.MIMEType]; !dup {
			types.WriteString(t.MIMEType + ";")
		}
		defaults[t.MIMEType] = filepath.Base(entry)
		if t.Defines {
			fmt.Fprintf(&defined, "<mime-type type=%q><comment>%s</comment><glob pattern=\"*.%s\"/></mime-type>\n",
				t.MIMEType, xmlText(t.Description), ext)
		}
	}
	line, err := execLine(r.Executable, r.Args)
	if err != nil {
		return err
	}
	if err := writeAtomic(entry, handlerEntry(r.AppID, r.Name, line, "%U", types.String()), 0o644); err != nil {
		return err
	}
	if defined.Len() > 0 {
		doc := "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<mime-info xmlns=\"http://www.freedesktop.org/standards/shared-mime-info\">\n" +
			defined.String() + "</mime-info>\n"
		if err := writeAtomic(mimeXML, []byte(doc), 0o644); err != nil {
			return err
		}
		mimedb.Update(filepath.Join(data, "mime"))
	}
	return editDefaults(defaults, "")
}

// UnregisterDocumentTypes removes what [RegisterDocumentTypes] wrote for
// appID. It is not an error for there to be nothing.
func UnregisterDocumentTypes(appID string) error {
	if osDocuments != nil {
		if err := checkAppID(appID); err != nil {
			return err
		}
		return osDocuments.unregister(appID)
	}
	entry, mimeXML, data, err := documentFiles(appID)
	if err != nil {
		return err
	}
	owned, err := ownsEntry(entry, appID)
	if err != nil || !owned {
		return err
	}
	if err := os.Remove(mimeXML); err == nil {
		mimedb.Update(filepath.Join(data, "mime"))
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return removeEntry(entry, appID)
}

// DocumentTypesRegistered reports whether appID registered document types.
func DocumentTypesRegistered(appID string) (bool, error) {
	if osDocuments != nil {
		if err := checkAppID(appID); err != nil {
			return false, err
		}
		return osDocuments.registered(appID)
	}
	entry, _, _, err := documentFiles(appID)
	if err != nil {
		return false, err
	}
	return ownsEntry(entry, appID)
}

// DocumentsInArgs returns the absolute paths of the existing files among a
// command line's arguments, given as paths or file: URLs, each once.
func DocumentsInArgs(args []string) []string { return applink.Documents(args) }
