package oneplatform_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestDocsCompile builds every Go block of the pages in docs, each as a file of
// its own. The programs are built and never run. A block after the line
// "<!-- goos: js -->" is built for the web.
func TestDocsCompile(t *testing.T) {
	if testing.Short() || runtime.GOOS == "js" || runtime.GOOS == "android" || runtime.GOOS == "ios" {
		t.Skip("builds programs")
	}
	pages, err := filepath.Glob("docs/*.md")
	if err != nil || len(pages) == 0 {
		t.Fatal("no pages in docs:", err)
	}
	// Inside the module, so that the blocks import this checkout; "./..."
	// passes over a directory whose name starts with an underscore.
	dir, err := os.MkdirTemp(".", "_docs")
	if err != nil {
		t.Skip("the source tree is read-only:", err)
	}
	defer os.RemoveAll(dir)

	packages := map[string][]string{} // by GOOS, "" for the host
	for _, page := range pages {
		data, err := os.ReadFile(page)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
		goos := ""
		for i := 0; i < len(lines); i++ {
			if v, ok := strings.CutPrefix(lines[i], "<!-- goos: "); ok {
				goos = strings.TrimSuffix(v, " -->")
				continue
			}
			if lines[i] != "```go" {
				continue
			}
			first := i + 1
			for i++; i < len(lines) && lines[i] != "```"; i++ {
			}
			// The name says which page and line a compiler error is from.
			name := fmt.Sprintf("%s_%d", strings.TrimSuffix(filepath.Base(page), ".md"), first+1)
			pkg := filepath.Join(dir, name)
			if err := os.Mkdir(pkg, 0o700); err != nil {
				t.Fatal(err)
			}
			src := strings.Join(lines[first:i], "\n") + "\n"
			if err := os.WriteFile(filepath.Join(pkg, "main.go"), []byte(src), 0o600); err != nil {
				t.Fatal(err)
			}
			packages[goos] = append(packages[goos], "./"+filepath.ToSlash(pkg))
			goos = ""
		}
	}
	if len(packages[""]) == 0 {
		t.Fatal("no Go blocks found")
	}
	for goos, list := range packages {
		// vet type-checks without writing programs, and catches misuse too.
		cmd := exec.Command("go", append([]string{"vet"}, list...)...)
		if goos != "" {
			cmd.Env = append(os.Environ(), "GOOS="+goos, "GOARCH=wasm")
		}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("%s: %v\n%s", goos, err, out)
		}
	}
}
