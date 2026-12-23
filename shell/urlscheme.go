package shell

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"recursiveai.org/go/oneplatform/internal/applink"
)

// ErrInvalidScheme is returned for a URL scheme that is not one, or that
// belongs to browsers and file managers (http, https, file, ftp, mailto,
// javascript, data, about, blob, ws, wss).
var ErrInvalidScheme = errors.New("shell: invalid URL scheme")

// MaxURLLength is the longest link accepted, in bytes.
const MaxURLLength = applink.MaxLength

// ValidScheme reports whether an application may register for scheme.
func ValidScheme(scheme string) bool { return applink.Registrable(scheme) }

// LinksInArgs returns the command-line arguments that are links with one of
// the schemes, at most [MaxURLLength] long and free of control characters.
// Treat them as untrusted input.
func LinksInArgs(args []string, schemes ...string) []string { return applink.InArgs(args, schemes) }

func checkScheme(s string) error {
	if !applink.Registrable(s) {
		return fmt.Errorf("%w: %q", ErrInvalidScheme, s)
	}
	return nil
}

// osSchemes replaces the desktop entries where the system has its own
// registry of URL protocols (Windows).
var osSchemes interface {
	register(URLScheme) error
	unregister(appID, scheme string) error
	registered(appID, scheme string) (bool, error)
}

func checkRegistration(appID, scheme string) error {
	if err := checkAppID(appID); err != nil {
		return err
	}
	return checkScheme(scheme)
}

// URLScheme registers a program as the handler of a link scheme.
type URLScheme struct {
	// Scheme is the part before the colon, such as "notes".
	Scheme string
	// AppID names the application, as org.example.Notes.
	AppID string
	// Name is shown by the desktop; empty uses AppID.
	Name string
	// Executable is the program to start; empty is the running one. The link
	// follows Args.
	Executable string
	Args       []string
}

func schemeEntry(appID, scheme string) (string, error) {
	if err := requireDesktopEntries("URL schemes"); err != nil {
		return "", err
	}
	if err := checkAppID(appID); err != nil {
		return "", err
	}
	if err := checkScheme(scheme); err != nil {
		return "", err
	}
	dir, err := dataHome()
	return filepath.Join(dir, "applications", appID+"."+strings.ToLower(scheme)+"-handler.desktop"), err
}

// RegisterURLScheme makes the program the user's handler for r.Scheme (Linux:
// a desktop entry and the default in mimeapps.list). A later launch gets the
// link as an argument; use [Acquire] to hand it to the running copy.
//
// On Windows it writes the scheme's key in the user's Software\Classes. What
// another program had in the values it writes is kept aside there for
// [UnregisterURLScheme] to put back.
//
// macOS takes schemes from the application bundle instead (see
// [InfoPlistURLTypes]): there the error is an [*UnavailableError].
func RegisterURLScheme(r URLScheme) error {
	if osSchemes != nil {
		if err := checkRegistration(r.AppID, r.Scheme); err != nil {
			return err
		}
		return osSchemes.register(r)
	}
	path, err := schemeEntry(r.AppID, r.Scheme)
	if err != nil {
		return err
	}
	exec, err := execLine(r.Executable, r.Args)
	if err != nil {
		return err
	}
	mimeType := "x-scheme-handler/" + strings.ToLower(r.Scheme)
	if err := writeAtomic(path, handlerEntry(r.AppID, r.Name, exec, "%u", mimeType+";"), 0o644); err != nil {
		return err
	}
	return editDefaults(map[string]string{mimeType: filepath.Base(path)}, "")
}

// UnregisterURLScheme removes what [RegisterURLScheme] wrote for appID. It is
// not an error for there to be nothing.
//
// On Windows the values registration replaced come back and everything else in
// the key stays. If another program has set its own command since, the scheme
// is its now: only this application's mark is removed. A registration its
// installer wrote, marked with AppID, is removed value by value.
func UnregisterURLScheme(appID, scheme string) error {
	if osSchemes != nil {
		if err := checkRegistration(appID, scheme); err != nil {
			return err
		}
		return osSchemes.unregister(appID, scheme)
	}
	path, err := schemeEntry(appID, scheme)
	if err != nil {
		return err
	}
	return removeEntry(path, appID)
}

func removeEntry(path, appID string) error {
	owned, err := ownsEntry(path, appID)
	if err != nil || !owned {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return editDefaults(nil, filepath.Base(path))
}

// URLSchemeRegistered reports whether appID registered for scheme.
func URLSchemeRegistered(appID, scheme string) (bool, error) {
	if osSchemes != nil {
		if err := checkRegistration(appID, scheme); err != nil {
			return false, err
		}
		return osSchemes.registered(appID, scheme)
	}
	path, err := schemeEntry(appID, scheme)
	if err != nil {
		return false, err
	}
	return ownsEntry(path, appID)
}

// The functions below return the parts of a package's manifest that declare
// what [RegisterURLScheme] does at run time; a packager pastes them in. They
// work on every system.

func xmlText(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

// DesktopSchemeEntry returns the desktop-entry lines for the schemes.
func DesktopSchemeEntry(schemes ...string) (string, error) {
	var b strings.Builder
	for _, s := range schemes {
		if err := checkScheme(s); err != nil {
			return "", err
		}
		b.WriteString("x-scheme-handler/" + strings.ToLower(s) + ";")
	}
	return "MimeType=" + b.String() + "\n", nil
}

// MSIXProtocol returns an MSIX manifest's protocol extension.
func MSIXProtocol(scheme, displayName string) (string, error) {
	if err := checkScheme(scheme); err != nil {
		return "", err
	}
	return `<uap:Extension Category="windows.protocol"><uap:Protocol Name="` + strings.ToLower(scheme) + `"><uap:DisplayName>` +
		xmlText(displayName) + `</uap:DisplayName></uap:Protocol></uap:Extension>`, nil
}

// MSIXStartupTask returns an MSIX manifest's extension that starts the program
// at sign-in.
func MSIXStartupTask(taskID, displayName, executable string) string {
	return `<desktop:Extension Category="windows.startupTask" Executable="` + xmlText(executable) +
		`" EntryPoint="Windows.FullTrustApplication"><desktop:StartupTask TaskId="` + xmlText(taskID) +
		`" Enabled="true" DisplayName="` + xmlText(displayName) + `"/></desktop:Extension>`
}

// InfoPlistURLTypes returns the CFBundleURLTypes entry of an Info.plist.
func InfoPlistURLTypes(bundleName string, schemes ...string) (string, error) {
	var b strings.Builder
	for _, s := range schemes {
		if err := checkScheme(s); err != nil {
			return "", err
		}
		b.WriteString("<string>" + strings.ToLower(s) + "</string>")
	}
	return "<key>CFBundleURLTypes</key><array><dict><key>CFBundleURLName</key><string>" + xmlText(bundleName) +
		"</string><key>CFBundleURLSchemes</key><array>" + b.String() + "</array></dict></array>", nil
}

// AndroidIntentFilter returns an AndroidManifest.xml intent filter for the
// schemes.
func AndroidIntentFilter(schemes ...string) (string, error) {
	var b strings.Builder
	for _, s := range schemes {
		if err := checkScheme(s); err != nil {
			return "", err
		}
		b.WriteString(`<data android:scheme="` + strings.ToLower(s) + `"/>`)
	}
	return `<intent-filter><action android:name="android.intent.action.VIEW"/><category android:name="android.intent.category.DEFAULT"/>` +
		`<category android:name="android.intent.category.BROWSABLE"/>` + b.String() + `</intent-filter>`, nil
}
