//go:build !windows && !(darwin && !ios && (amd64 || arm64))

package speech

var openEngine func(silent bool) (engine, error)
