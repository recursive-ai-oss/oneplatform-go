//go:build darwin && !ios && (amd64 || arm64)

package darwin

// PostAccessibilityNotification raises an NSAccessibility notification on an
// element (NSAccessibilityPostNotificationWithUserInfo). userInfo may be 0. It
// must be called on the main thread.
func PostAccessibilityNotification(element ID, name string, userInfo ID) {
	fn := symbol("NSAccessibilityPostNotificationWithUserInfo")
	if fn == 0 || element == 0 {
		return
	}
	invoke(fn, []uintptr{element, String(name), userInfo}, nil)
}

// AccessibilityRoleDescription returns the system's localised name for a role
// and subrole (NSAccessibilityRoleDescription); subrole may be 0. The string
// is autoreleased.
func AccessibilityRoleDescription(role, subrole ID) ID {
	fn := symbol("NSAccessibilityRoleDescription")
	if fn == 0 || role == 0 {
		return 0
	}
	return invoke(fn, []uintptr{role, subrole}, nil).r0
}
