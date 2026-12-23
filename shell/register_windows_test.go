//go:build windows

package shell

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

// The names are the test's own, so nothing the user chose is touched.
func testNames() (appID, scheme, ext string) {
	n := fmt.Sprintf("%d", os.Getpid())
	return "org.example.oneplatform-test" + n, "oneplatform-test" + n, "optest" + n
}

func classValue(key, name string) string {
	v, ok := w32.UserRegString(classesKey+key, name)
	if !ok {
		return "(none)"
	}
	return v
}

func TestWindowsURLScheme(t *testing.T) {
	appID, scheme, _ := testNames()
	t.Cleanup(func() { _ = w32.UserRegDeleteTree(classesKey + scheme) })
	is := func(id string, want bool) {
		t.Helper()
		if got, err := URLSchemeRegistered(id, scheme); err != nil || got != want {
			t.Fatalf("registered for %s: %v %v, want %v", id, got, err, want)
		}
	}
	is(appID, false)
	if _, ok := w32.UserRegString(classesKey+scheme, ""); ok {
		t.Fatal("asking created the key")
	}
	if err := RegisterURLScheme(URLScheme{Scheme: scheme, AppID: appID, Name: "Test", Executable: `C:\a b\links.exe`, Args: []string{"--link"}}); err != nil {
		t.Fatal(err)
	}
	is(appID, true)
	is(appID+".other", false)
	if got, want := classValue(scheme+`\shell\open\command`, ""), `"C:\a b\links.exe" --link "%1"`; got != want {
		t.Errorf("command %q, want %q", got, want)
	}
	if got := classValue(scheme, "URL Protocol"); got != "" {
		t.Errorf("URL Protocol %q", got)
	}
	if err := UnregisterURLScheme(appID+".other", scheme); err != nil {
		t.Fatal(err)
	}
	is(appID, true)
	if err := UnregisterURLScheme(appID, scheme); err != nil {
		t.Fatal(err)
	}
	is(appID, false)
	if _, ok := w32.UserRegString(classesKey+scheme, ownerValue); ok {
		t.Error("the key is still there")
	}
}

// Registering over another program's scheme and unregistering leaves that
// program's registration as it was.
func TestWindowsURLSchemeOfAnother(t *testing.T) {
	appID, scheme, _ := testNames()
	key := classesKey + scheme + "other"
	scheme += "other"
	t.Cleanup(func() { _ = w32.UserRegDeleteTree(key) })
	theirs := []struct {
		sub, name string
		v         claimValue
	}{
		{"", "", claimString("URL:Theirs")},
		{"", "URL Protocol", claimString("")},
		{"", "Extra", claimString("1")},
		{`\DefaultIcon`, "", claimValue{2, claimString(`%SystemRoot%\x.exe,0`).data}}, // REG_EXPAND_SZ
		{`\shell\open\command`, "", claimString(`"C:\theirs.exe" "%1"`)},
	}
	store := userRegistry{}
	for _, v := range theirs {
		if err := store.set(key+v.sub, v.name, v.v); err != nil {
			t.Fatal(err)
		}
	}
	if err := RegisterURLScheme(URLScheme{Scheme: scheme, AppID: appID, Executable: `C:\ours.exe`}); err != nil {
		t.Fatal(err)
	}
	if got, err := URLSchemeRegistered(appID, scheme); err != nil || !got {
		t.Fatalf("registered: %v %v", got, err)
	}
	if err := UnregisterURLScheme(appID, scheme); err != nil {
		t.Fatal(err)
	}
	for _, v := range theirs {
		if got, ok, err := store.value(key+v.sub, v.name); err != nil || !ok || got != v.v {
			t.Errorf("%s %q: %v %v %v", v.sub, v.name, got, ok, err)
		}
	}
	if _, ok, _ := store.value(key, ownerValue); ok {
		t.Error("the mark is left")
	}
}

func TestWindowsDocumentTypes(t *testing.T) {
	appID, _, ext := testNames()
	other, class := ext+"b", appID+".document"
	t.Cleanup(func() { _ = UnregisterDocumentTypes(appID) })
	types := func(exts ...string) DocumentTypes {
		r := DocumentTypes{AppID: appID, Name: "Test", Executable: `C:\kit\docs.exe`}
		for _, e := range exts {
			r.Types = append(r.Types, DocumentType{Extension: "." + e, MIMEType: "application/x-" + e})
		}
		return r
	}
	if err := RegisterDocumentTypes(types(ext, other)); err != nil {
		t.Fatal(err)
	}
	if got, err := DocumentTypesRegistered(appID); err != nil || !got {
		t.Fatalf("registered: %v %v", got, err)
	}
	if got, want := classValue(class+`\shell\open\command`, ""), `"C:\kit\docs.exe" "%1"`; got != want {
		t.Errorf("command %q, want %q", got, want)
	}
	for _, e := range []string{ext, other} {
		if got := classValue("."+e, ""); got != class {
			t.Errorf(".%s opens with %q", e, got)
		}
		if got := classValue("."+e+`\OpenWithProgids`, class); got != "" {
			t.Errorf(".%s OpenWithProgids %q", e, got)
		}
	}
	// Registering fewer types takes the rest back.
	if err := RegisterDocumentTypes(types(ext)); err != nil {
		t.Fatal(err)
	}
	if got := classValue("."+other+`\OpenWithProgids`, class); got != "(none)" {
		t.Errorf("the dropped type is still offered: %q", got)
	}
	if err := UnregisterDocumentTypes(appID); err != nil {
		t.Fatal(err)
	}
	if got, err := DocumentTypesRegistered(appID); err != nil || got {
		t.Fatalf("still registered: %v %v", got, err)
	}
	if got := classValue("."+ext, ""); got != "(none)" {
		t.Errorf("the default was left: %q", got)
	}
}

func TestWindowsRecentDocuments(t *testing.T) {
	// The shell lists nothing from the temporary folder, so the file goes beside
	// the package.
	dir, err := os.MkdirTemp(".", "recent-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if dir, err = filepath.Abs(dir); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, fmt.Sprintf("oneplatform-recent-%d.txt", os.Getpid()))
	if err := os.WriteFile(path, []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	shortcuts := func() (found []string) {
		err := inApartment(func() error {
			dir := w32.RecentFolder()
			entries, err := os.ReadDir(dir)
			for _, e := range entries {
				if target, ok := w32.ShortcutTarget(filepath.Join(dir, e.Name())); ok && strings.EqualFold(filepath.Base(target), filepath.Base(path)) {
					found = append(found, e.Name())
				}
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return found
	}
	t.Cleanup(func() { _ = ClearRecentDocuments("") })
	if err := AddRecentDocument(path, "", ""); err != nil {
		t.Fatal(err)
	}
	// The shell writes the shortcut after the call returns.
	for end := time.Now().Add(15 * time.Second); len(shortcuts()) == 0; time.Sleep(200 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("no shortcut in %s: is recording of recent files turned off?", w32.RecentFolder())
		}
	}
	t.Log("shortcuts:", shortcuts())
	if err := ClearRecentDocuments(""); err != nil {
		t.Fatal(err)
	}
	if left := shortcuts(); len(left) != 0 {
		t.Fatal("left behind:", left)
	}
}
