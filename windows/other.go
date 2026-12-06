//go:build !windows

package windows

func allowForeground(int) bool                { return false }
func attachParentConsole() bool               { return false }
func packageIdentity() (string, string, bool) { return "", "", false }
