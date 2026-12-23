//go:build !(darwin && !ios && (amd64 || arm64))

package presence

import "context"

func can(Options) (Result, error) { return NotAvailable, nil }

func confirm(context.Context, string, Options) (Result, error) { return NotAvailable, nil }
