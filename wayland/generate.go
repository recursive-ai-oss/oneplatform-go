//go:build linux

package wayland

//go:generate go run recursiveai.org/go/oneplatform/tools/wlgen -in xml -out . -pkg wayland -tags linux
