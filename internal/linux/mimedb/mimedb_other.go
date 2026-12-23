//go:build !linux

package mimedb

// Update does nothing where there is no shared MIME-info database.
func Update(string) {}
