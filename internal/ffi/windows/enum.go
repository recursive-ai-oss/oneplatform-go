//go:build windows

package windows

import (
	"sync"
	"syscall"
)

// The system's enumerators take a callback, and a callback made with
// syscall.NewCallback is never freed (a process has about 2000). So each shape
// of enumerator has one, made once, and the Go function of a running
// enumeration is found by the number passed as its LPARAM.
var enums struct {
	sync.Mutex
	next uintptr
	run  map[uintptr]any
}

// enumerating registers f until done is called and returns its number.
func enumerating(f any) (id uintptr, done func()) {
	enums.Lock()
	defer enums.Unlock()
	if enums.run == nil {
		enums.run = map[uintptr]any{}
	}
	enums.next++
	id = enums.next
	enums.run[id] = f
	return id, func() {
		enums.Lock()
		defer enums.Unlock()
		delete(enums.run, id)
	}
}

func enumerator(id uintptr) any {
	enums.Lock()
	defer enums.Unlock()
	return enums.run[id]
}

// windowEnum is the WNDENUMPROC.
var windowEnum = sync.OnceValue(func() uintptr {
	return syscall.NewCallback(func(h, id uintptr) uintptr {
		f, ok := enumerator(id).(func(uintptr) bool)
		return b2u(ok && f(h))
	})
})

// monitorEnum is the MONITORENUMPROC.
var monitorEnum = sync.OnceValue(func() uintptr {
	return syscall.NewCallback(func(mon, _, _, id uintptr) uintptr {
		f, ok := enumerator(id).(func(uintptr) bool)
		return b2u(ok && f(mon))
	})
})

// enumMonitors calls f for each display until f returns false
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-enumdisplaymonitors).
func enumMonitors(f func(mon uintptr) bool) {
	id, done := enumerating(f)
	defer done()
	pEnumDisplayMonitors.Call(0, 0, monitorEnum(), id)
}
