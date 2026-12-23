// Package pointers says which pointing devices a Linux kernel has, from its
// list of input devices.
package pointers

import (
	"bufio"
	"io"
	"os"
	"strconv"
	"strings"
)

// maxList bounds what is read of the list.
const maxList = 1 << 20

// propDirect is INPUT_PROP_DIRECT's bit (linux/input-event-codes.h): the
// pointer is where the device is touched, a touch screen.
const propDirect = 1 << 1

// Path is where the kernel lists its input devices; tests replace it.
var Path = "/proc/bus/input/devices"

// Read reports whether there is a mouse or touchpad, and a touch screen. Both
// are false where the list cannot be read.
func Read() (mouse, touch bool) {
	f, err := os.Open(Path)
	if err != nil {
		return false, false
	}
	defer f.Close()
	return Parse(f)
}

// Parse reads the list: blocks of lines separated by an empty one, where
// "H: Handlers=" names the drivers and "B: PROP=" the device's properties.
func Parse(r io.Reader) (mouse, touch bool) {
	var handler, direct bool
	end := func() {
		switch {
		case direct:
			touch = true
		case handler:
			mouse = true
		}
		handler, direct = false, false
	}
	s := bufio.NewScanner(io.LimitReader(r, maxList))
	for s.Scan() {
		line := s.Text()
		if line == "" {
			end()
		} else if v, ok := strings.CutPrefix(line, "H: Handlers="); ok {
			for _, h := range strings.Fields(v) {
				if n, ok := strings.CutPrefix(h, "mouse"); ok && n != "" {
					handler = true
				}
			}
		} else if v, ok := strings.CutPrefix(line, "B: PROP="); ok {
			bits, err := strconv.ParseUint(strings.TrimSpace(v), 16, 64)
			direct = err == nil && bits&propDirect != 0
		}
	}
	end()
	return mouse, touch
}
