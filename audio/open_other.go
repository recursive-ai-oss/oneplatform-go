//go:build (!linux || android) && !windows && !(darwin && !ios && (amd64 || arm64))

package audio

func openDevice(Format, config) (device, error) { return nil, ErrUnsupported }
