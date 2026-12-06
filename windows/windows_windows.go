//go:build windows

package windows

import w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"

func allowForeground(pid int) bool {
	if pid < 0 {
		return w32.AllowSetForegroundWindow(^uint32(0)) // ASFW_ANY
	}
	return w32.AllowSetForegroundWindow(uint32(pid))
}

func attachParentConsole() bool { return w32.AttachParentConsole() }

func packageIdentity() (string, string, bool) { return w32.CurrentPackage() }
