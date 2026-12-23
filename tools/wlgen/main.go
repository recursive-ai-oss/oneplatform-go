// Command wlgen generates package wayland's protocol bindings from Wayland
// protocol XML files.
//
//	wlgen -in internal/wayland/xml -out internal/wayland -pkg wayland
//
// Every *.xml file in -in becomes proto_<name>.go in -out; output is
// deterministic and gofmt'd.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"recursiveai.org/go/oneplatform/internal/wlgen"
)

func main() {
	in := flag.String("in", ".", "directory of protocol XML files")
	out := flag.String("out", ".", "directory for the generated Go files")
	pkg := flag.String("pkg", "wayland", "package name of the generated files")
	tags := flag.String("tags", "", "build constraint written to each generated file")
	flag.Parse()
	if err := run(*in, *out, *pkg, *tags); err != nil {
		fmt.Fprintln(os.Stderr, "wlgen:", err)
		os.Exit(1)
	}
}

func run(in, out, pkg, tags string) error {
	files, err := filepath.Glob(filepath.Join(in, "*.xml"))
	if err != nil {
		return err
	}
	sort.Strings(files)
	var ps []*wlgen.Protocol
	for _, f := range files {
		r, err := os.Open(f)
		if err != nil {
			return err
		}
		p, err := wlgen.Parse(r)
		r.Close()
		if err != nil {
			return fmt.Errorf("%s: %w", f, err)
		}
		ps = append(ps, p)
	}
	idx, err := wlgen.NewIndex(ps)
	if err != nil {
		return err
	}
	for _, p := range ps {
		src, err := wlgen.Generate(p, idx, pkg, tags)
		if err != nil {
			return err
		}
		name := filepath.Join(out, "proto_"+p.Name+".go")
		if err := os.WriteFile(name, src, 0o644); err != nil {
			return err
		}
	}
	return nil
}
