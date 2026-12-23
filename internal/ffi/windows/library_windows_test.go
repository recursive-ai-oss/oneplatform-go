package windows

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
)

const libraryChild = "ONEPLATFORM_TEST_LIBRARIES"

// declared returns the names of the libraries the package's source declares.
func declared(t *testing.T) []string {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`systemLibrary\("([^"]+)"\)`)
	var names []string
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range re.FindAllStringSubmatch(string(src), -1) {
			names = append(names, m[1])
		}
	}
	if len(names) < 15 {
		t.Fatalf("only %d libraries found: %v", len(names), names)
	}
	return names
}

// A copy of the test program runs beside files that carry the names of the
// system libraries, and every library must still come from System32. The files
// are copies of version.dll, so loading one does no harm.
func TestLibrariesComeFromSystem32(t *testing.T) {
	if mode := os.Getenv(libraryChild); mode != "" {
		childLoads(t, mode, strings.Split(os.Getenv(libraryChild+"_NAMES"), ","))
		return
	}
	names := declared(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	copyFile := func(from, to string) {
		b, err := os.ReadFile(from)
		if err == nil {
			err = os.WriteFile(filepath.Join(dir, to), b, 0o700)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	copyFile(self, "child.exe")
	for _, name := range names {
		if name != "kernel32.dll" {
			copyFile(filepath.Join(system32(), "version.dll"), name)
		}
	}
	// "by name" shows that the files are where a search would find them.
	for _, mode := range []string{"by name", "system"} {
		cmd := exec.Command(filepath.Join(dir, "child.exe"), "-test.run=^TestLibrariesComeFromSystem32$", "-test.v")
		cmd.Env = append(os.Environ(), libraryChild+"="+mode, libraryChild+"_NAMES="+strings.Join(names, ","))
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("%s: %v\n%s", mode, err, out)
		}
	}
}

func system32() string { return filepath.Join(os.Getenv("SystemRoot"), "System32") }

func childLoads(t *testing.T, mode string, names []string) {
	// dwmapi is not among the libraries Windows always takes from System32,
	// and nothing has loaded it yet.
	const probe = "dwmapi.dll"
	getHandle := SystemProc("kernel32.dll", "GetModuleHandleW")
	if h, _ := getHandle.invoke(elems(UTF16(probe))); h != 0 {
		t.Fatalf("%s is loaded already, so this shows nothing", probe)
	}
	if mode == "by name" {
		d, err := syscall.LoadDLL(probe)
		if err != nil {
			t.Fatal(err)
		}
		if path := modulePath(t, uintptr(d.Handle)); strings.EqualFold(filepath.Dir(path), system32()) {
			t.Fatalf("a load by name gave %s, not the file beside the program", path)
		}
		return
	}
	for _, name := range names {
		h, err := systemLibrary(name).load()
		// Some editions of Windows lack some libraries, the media ones for one.
		if errors.Is(err, syscall.Errno(126)) { // ERROR_MOD_NOT_FOUND
			t.Logf("%s: not on this system", name)
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if path := modulePath(t, h); !strings.EqualFold(filepath.Dir(path), system32()) {
			t.Errorf("%s came from %s", name, path)
		}
	}
}

func modulePath(t *testing.T, h uintptr) string {
	var buf [1024]uint16
	n, errno := SystemProc("kernel32.dll", "GetModuleFileNameW").invoke(val(h), elems(buf[:]), val(uintptr(len(buf))))
	if n == 0 {
		t.Fatalf("GetModuleFileNameW: %v", errno)
	}
	return FromUTF16(buf[:])
}
