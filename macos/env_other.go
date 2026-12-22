//go:build !(darwin && !ios && (amd64 || arm64))

package macos

import "os"

// Setenv is os.Setenv: there is no separate C environment to set.
func Setenv(name, value string) error { return os.Setenv(name, value) }

// Getenv is os.LookupEnv.
func Getenv(name string) (string, bool) { return os.LookupEnv(name) }
