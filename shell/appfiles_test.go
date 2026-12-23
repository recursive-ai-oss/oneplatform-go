//go:build linux

package shell_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"recursiveai.org/go/oneplatform/shell"
)

func homes(t *testing.T) (data, config string) {
	dir := t.TempDir()
	data, config = filepath.Join(dir, "data"), filepath.Join(dir, "config")
	t.Setenv("HOME", dir)
	t.Setenv("XDG_DATA_HOME", data)
	t.Setenv("XDG_CONFIG_HOME", config)
	t.Setenv("PATH", "") // no update-mime-database
	return data, config
}

func read(t *testing.T, path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Unregistering takes back the program's own entry and default and nothing
// else in the files other programs share.
func TestRegistrationsKeepOthers(t *testing.T) {
	data, config := homes(t)
	list := filepath.Join(config, "mimeapps.list")
	if err := os.MkdirAll(config, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(list, []byte("[Added Associations]\nimage/png=a.desktop;\n[Default Applications]\nimage/png=other.desktop\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := shell.RegisterURLScheme(shell.URLScheme{Scheme: "MyApp", AppID: "org.example.a", Executable: "/opt/a b/x", Args: []string{"--url"}}); err != nil {
		t.Fatal(err)
	}
	entry := read(t, filepath.Join(data, "applications", "org.example.a.myapp-handler.desktop"))
	if !strings.Contains(entry, "Exec=\"/opt/a b/x\" --url %u\n") || !strings.Contains(read(t, list), "x-scheme-handler/myapp=org.example.a.myapp-handler.desktop\n") {
		t.Fatalf("entry:\n%s\nlist:\n%s", entry, read(t, list))
	}
	if err := shell.UnregisterURLScheme("org.example.a", "myapp"); err != nil {
		t.Fatal(err)
	}
	want := "[Added Associations]\nimage/png=a.desktop;\n[Default Applications]\nimage/png=other.desktop\n"
	if got := read(t, list); got != want {
		t.Fatalf("list:\n%s", got)
	}
	for _, err := range []error{
		shell.RegisterURLScheme(shell.URLScheme{Scheme: "https", AppID: "org.example.a"}),
		shell.RegisterURLScheme(shell.URLScheme{Scheme: "ok", AppID: "../x"}),
	} {
		if !errors.Is(err, shell.ErrInvalidScheme) && !errors.Is(err, shell.ErrInvalidID) {
			t.Fatal(err)
		}
	}
}

func TestRecentDocuments(t *testing.T) {
	data, _ := homes(t)
	a, b := filepath.Join(data, "a & b.md"), filepath.Join(data, "c.txt")
	if err := os.MkdirAll(data, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{a, b} {
		if err := os.WriteFile(f, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, step := range []error{
		shell.AddRecentDocument(a, "text/markdown", "mine"), shell.AddRecentDocument(b, "", "mine"),
		shell.AddRecentDocument(b, "", "theirs"), shell.ClearRecentDocuments("mine"),
	} {
		if step != nil {
			t.Fatal(step)
		}
	}
	got := read(t, filepath.Join(data, "recently-used.xbel"))
	if strings.Contains(got, "a%20&") || strings.Contains(got, `name="mine"`) || !strings.Contains(got, `name="theirs"`) || !strings.Contains(got, "c.txt") {
		t.Fatal(got)
	}
}
