//go:build windows

package shell

// Windows finds the handler of a protocol or a file type under
// HKEY_CURRENT_USER\Software\Classes
// (https://learn.microsoft.com/windows/win32/shell/fa-file-types and
// https://learn.microsoft.com/previous-versions/windows/internet-explorer/ie-developer/platform-apis/aa767914(v=vs.85)).
// Every registration is marked with the application's ID, and only what
// carries that mark is taken back.

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"syscall"

	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

const (
	classesKey = `Software\Classes\`
	// extensionsValue lists, on the application's class, the extensions it
	// was registered for.
	extensionsValue = "OneAppExtensions"
)

type winClasses struct{}

type winSchemes struct{}

func init() {
	osDocuments = winClasses{}
	osSchemes = winSchemes{}
}

// openCommand is the command line of an open verb. The program is always
// quoted and %1 is the file or link.
func openCommand(executable string, args []string) (command, program string, err error) {
	if executable == "" {
		if executable, err = os.Executable(); err != nil {
			return "", "", err
		}
	}
	command = `"` + executable + `"`
	for _, a := range args {
		command += " " + syscall.EscapeArg(a)
	}
	if strings.Contains(executable, `"`) || strings.ContainsAny(command, "\x00\n\r") {
		return "", "", errors.New("shell: a command holds a quote in the program or a control character")
	}
	return command + ` "%1"`, executable, nil
}

// setValues writes {key, name, data} strings under the user's classes.
func setValues(values [][3]string) error {
	for _, v := range values {
		if err := w32.RegSetString(classesKey+v[0], v[1], v[2]); err != nil {
			return fmt.Errorf("shell: %w", err)
		}
	}
	return nil
}

func ownedBy(key, appID string) bool {
	owner, ok := w32.UserRegString(classesKey+key, ownerValue)
	return ok && owner == appID
}

func displayName(name, appID string) string {
	if name == "" {
		return appID
	}
	return name
}

// userRegistry is HKEY_CURRENT_USER as claimStore.
type userRegistry struct{}

func (userRegistry) value(key, name string) (claimValue, bool, error) {
	kind, data, ok, err := w32.UserRegValue(key, name)
	return claimValue{kind, string(data)}, ok, err
}

func (userRegistry) set(key, name string, v claimValue) error {
	return w32.UserRegSet(key, name, v.kind, []byte(v.data))
}

func (userRegistry) remove(key, name string) error { return w32.UserRegDeleteValue(key, name) }
func (userRegistry) removeTree(key string) error   { return w32.UserRegDeleteTree(key) }
func (userRegistry) removeEmpty(key string) error  { return w32.UserRegDeleteEmpty(key) }

func (winSchemes) register(r URLScheme) error {
	command, program, err := openCommand(r.Executable, r.Args)
	if err != nil {
		return err
	}
	err = claimScheme(userRegistry{}, classesKey+strings.ToLower(r.Scheme), r.AppID,
		[schemeOwner]string{"URL:" + displayName(r.Name, r.AppID), "", `"` + program + `",0`, command})
	w32.NotifyAssociationsChanged()
	if err != nil {
		return fmt.Errorf("shell: %w", err)
	}
	return nil
}

func (winSchemes) unregister(appID, scheme string) error {
	err := releaseScheme(userRegistry{}, classesKey+strings.ToLower(scheme), appID)
	w32.NotifyAssociationsChanged()
	if err != nil {
		return fmt.Errorf("shell: %w", err)
	}
	return nil
}

func (winSchemes) registered(appID, scheme string) (bool, error) {
	marked, recorded, current, err := schemeState(userRegistry{}, classesKey+strings.ToLower(scheme), appID)
	return marked && (!recorded || current), err
}

func documentClass(appID string) string { return appID + ".document" }

// registeredExtensions are those the application's class lists, checked again
// because anything may have written the value.
func registeredExtensions(class string) (out []string) {
	list, _ := w32.UserRegString(classesKey+class, extensionsValue)
	for _, ext := range strings.Split(list, ";") {
		if _, err := (DocumentType{Extension: ext, MIMEType: "a/b"}).check(); err == nil {
			out = append(out, strings.TrimPrefix(ext, "."))
		}
	}
	return out
}

// releaseExtension takes the class away from an extension.
func releaseExtension(ext, class string) error {
	key := classesKey + "." + ext
	err := w32.UserRegDeleteValue(key+`\OpenWithProgids`, class)
	if current, ok := w32.UserRegString(key, ""); ok && current == class {
		err = errors.Join(err, w32.UserRegDeleteValue(key, ""))
	}
	return errors.Join(err, w32.UserRegDeleteEmpty(key+`\OpenWithProgids`), w32.UserRegDeleteEmpty(key))
}

func (winClasses) register(r DocumentTypes) error {
	command, _, err := openCommand(r.Executable, r.Args)
	if err != nil {
		return err
	}
	class, name := documentClass(r.AppID), displayName(r.Name, r.AppID)
	var extensions []string
	// The class's own name is what Explorer shows as the file's type.
	kind := ""
	for _, t := range r.Types {
		ext, err := t.check()
		if err != nil {
			return err
		}
		ext = strings.ToLower(ext)
		if !slices.Contains(extensions, ext) {
			extensions = append(extensions, ext)
		}
		if kind == "" {
			kind = t.Description
		}
	}
	if kind == "" {
		kind = name
	}
	// An earlier registration may have covered more.
	for _, old := range registeredExtensions(class) {
		if !slices.Contains(extensions, old) {
			if err := releaseExtension(old, class); err != nil {
				return err
			}
		}
	}
	values := [][3]string{
		{class, "", kind},
		{class, ownerValue, r.AppID},
		{class, extensionsValue, strings.Join(extensions, ";")},
		{class + `\shell\open`, "FriendlyAppName", name},
		{class + `\shell\open\command`, "", command},
	}
	for _, ext := range extensions {
		values = append(values, [3]string{"." + ext + `\OpenWithProgids`, class, ""})
		// The default only where neither the user nor the machine has one.
		if current, _ := w32.ClassesRootString("."+ext, ""); current == "" {
			values = append(values, [3]string{"." + ext, "", class})
		}
	}
	err = setValues(values)
	w32.NotifyAssociationsChanged()
	return err
}

func (winClasses) unregister(appID string) error {
	class := documentClass(appID)
	if !ownedBy(class, appID) {
		return nil
	}
	for _, ext := range registeredExtensions(class) {
		if err := releaseExtension(ext, class); err != nil {
			return err
		}
	}
	err := w32.UserRegDeleteTree(classesKey + class)
	w32.NotifyAssociationsChanged()
	return err
}

func (winClasses) registered(appID string) (bool, error) {
	return ownedBy(documentClass(appID), appID), nil
}
