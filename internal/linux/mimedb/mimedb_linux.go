// Package mimedb rebuilds the user's shared MIME-info cache. It is apart so
// that nothing else in the library has to run a program.
package mimedb

import "os/exec"

// Update rebuilds the cache of the MIME directory dir with
// update-mime-database, which the freedesktop shared MIME-info specification
// makes the owner of the generated files. A system without the tool keeps the
// package file for the next rebuild, so failure is not reported.
func Update(dir string) {
	if tool, err := exec.LookPath("update-mime-database"); err == nil {
		_ = exec.Command(tool, dir).Run()
	}
}
