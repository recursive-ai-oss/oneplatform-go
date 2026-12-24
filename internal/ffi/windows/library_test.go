// This test reads source, so it runs on every system.

package windows

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// byName are the calls of package syscall that find a library by searching.
var byName = []string{"NewLazyDLL", "LoadDLL", "MustLoadDLL", "LoadLibrary"}

// otherLoads lists the ways a file loads a library other than through
// systemLibrary.
func otherLoads(t *testing.T, name string, src any) (out []string) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, 0)
	if err != nil {
		t.Fatal(err)
	}
	report := func(p token.Pos, what string) {
		out = append(out, fset.Position(p).String()+": "+what)
	}
	for _, im := range f.Imports {
		if im.Path.Value == `"syscall"` && im.Name != nil {
			report(im.Pos(), "renamed import of syscall")
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.SelectorExpr:
			if x, ok := n.X.(*ast.Ident); ok && x.Name == "syscall" && slices.Contains(byName, n.Sel.Name) {
				report(n.Pos(), "syscall."+n.Sel.Name)
			}
		case *ast.BasicLit:
			if s, err := strconv.Unquote(n.Value); err == nil && strings.HasPrefix(s, "LoadLibrary") {
				report(n.Pos(), s)
			}
		}
		return true
	})
	return out
}

func TestLibrariesAreLoadedOneWay(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Skip("no source tree")
	}
	var found []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		// Folders the go command ignores too; a test running beside this one
		// may make and remove such a folder at any time.
		if d.IsDir() && path != root && (strings.HasPrefix(d.Name(), ".") || strings.HasPrefix(d.Name(), "_")) {
			return filepath.SkipDir
		}
		// This file names what it looks for, and the Windows test loads by
		// name once to compare.
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasPrefix(d.Name(), "library_") {
			return nil
		}
		found = append(found, otherLoads(t, path, nil)...)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// The one expected: kernel32 and its LoadLibraryExW, in call.go.
	expected := 0
	for _, f := range found {
		if strings.Contains(f, "windows"+string(filepath.Separator)+"call.go:") &&
			(strings.HasSuffix(f, ": syscall.NewLazyDLL") || strings.HasSuffix(f, ": LoadLibraryExW")) {
			expected++
			continue
		}
		t.Errorf("%s; use systemLibrary or SystemProc", f)
	}
	if expected != 2 {
		t.Errorf("%d of the 2 loads expected in call.go", expected)
	}
}

func TestOtherLoadsAreFound(t *testing.T) {
	for name, body := range map[string]string{
		"lazy":    `var d = syscall.NewLazyDLL("a.dll")`,
		"load":    `func f() { syscall.LoadDLL("a.dll") }`,
		"must":    `var d = syscall.MustLoadDLL("a.dll")`,
		"library": `func f() { syscall.LoadLibrary("a.dll") }`,
		"entry":   `var p = lazy(k, "LoadLibraryW")`,
		"renamed": `import s "syscall"`,
	} {
		if len(otherLoads(t, name+".go", "package p\n"+body)) == 0 {
			t.Errorf("%s: not reported", name)
		}
	}
}
