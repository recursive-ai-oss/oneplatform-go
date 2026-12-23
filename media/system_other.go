//go:build !windows && !(darwin && !ios && (amd64 || arm64)) && !(linux && !android)

package media

const systemDecoders = false

func openSystem(string, bool, func() error) (*Reader, error) { return nil, ErrUnsupported }

func openRemote(string) (*Reader, error) { return nil, ErrUnsupported }

func systemContainer(string) bool { return false }

func canDecode(string) bool { return false }
