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

// audited are the only files that may turn Go memory into an address or call
// into the system with raw words they made: call.go holds pointers for the
// length of a call, and mem.go touches system memory only.
var audited = []string{"call.go", "mem.go"}

// rawCalls are the ways to reach a system function around call.go.
var rawCalls = []string{"SyscallN", "Syscall", "Syscall6", "Syscall9", "RawSyscall", "RawSyscall6",
	"NewProc", "FindProc", "MustFindProc", "GetProcAddress", "lazyProc"}

// violations lists what in a file could pass Go memory to the system without
// holding it. Without unsafe or reflect there is no way to get the address of
// Go memory as a word.
func violations(t *testing.T, name string, src any) (out []string) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	report := func(p token.Pos, what string) {
		out = append(out, fset.Position(p).String()+": "+what)
	}
	for _, c := range f.Comments {
		for _, l := range c.List {
			if strings.HasPrefix(l.Text, "//go:linkname") || strings.HasPrefix(l.Text, "//go:uintptr") {
				report(l.Pos(), "directive "+l.Text)
			}
		}
	}
	for _, im := range f.Imports {
		path, _ := strconv.Unquote(im.Path.Value)
		if path == "reflect" || path == "C" {
			report(im.Pos(), "import of "+path)
		}
		if (path == "unsafe" || path == "syscall") && im.Name != nil {
			report(im.Pos(), "renamed import of "+path)
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		s, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if x, ok := s.X.(*ast.Ident); ok && x.Name == "unsafe" {
			if !slices.Contains([]string{"Sizeof", "Offsetof", "Alignof"}, s.Sel.Name) {
				report(s.Pos(), "unsafe."+s.Sel.Name+"; pass the pointer with ref or elems")
			}
		}
		if slices.Contains(rawCalls, s.Sel.Name) {
			report(s.Pos(), s.Sel.Name+"; call through Proc or VtblCall")
		}
		return true
	})
	return out
}

func TestNoUnheldPointers(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, e := range entries {
		name := e.Name()
		if strings.HasSuffix(name, ".s") {
			t.Errorf("%s: assembly can call the system around call.go", name)
		}
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || slices.Contains(audited, name) {
			continue
		}
		checked++
		for _, v := range violations(t, name, nil) {
			t.Error(v)
		}
	}
	if checked < 20 {
		t.Fatalf("only %d files checked", checked)
	}
}

func TestViolationsAreFound(t *testing.T) {
	for name, body := range map[string]string{
		"address": `import "unsafe"
			func f(x *int) { p.Call(uintptr(unsafe.Pointer(x))) }`,
		"stored": `import "unsafe"
			func f(x *int) uintptr { q := unsafe.Pointer(x); return uintptr(q) }`,
		"reflect": `import "reflect"
			func f(x *int) { p.Call(reflect.ValueOf(x).Pointer()) }`,
		"raw call":  `func f() { syscall.SyscallN(0) }`,
		"own proc":  `func f() { user32.NewProc("X").Call() }`,
		"inner":     `func f(p Proc) { p.lazyProc.Call() }`,
		"directive": "//go:uintptrescapes\nfunc f(a ...uintptr) {}",
	} {
		if len(violations(t, name+".go", "package windows\n"+body)) == 0 {
			t.Errorf("%s: not reported", name)
		}
	}
}

// Nothing outside internal/ffi imports unsafe, so no other package of the
// module can make an address to hand to this one.
func TestUnsafeStaysInFFI(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Skip("no source tree")
	}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path == filepath.Join(root, "internal", "ffi") || d.Name() != ".." && path != root && (strings.HasPrefix(d.Name(), ".") || strings.HasPrefix(d.Name(), "_")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, im := range f.Imports {
			if im.Path.Value == `"unsafe"` {
				t.Errorf("%s imports unsafe", path)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
