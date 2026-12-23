package region

import (
	"strings"
	"syscall"
	"unicode/utf16"
)

// The user's Region settings are values of Control Panel\International in the
// registry.
func current() (s Settings) {
	key, err := syscall.UTF16PtrFromString(`Control Panel\International`)
	if err != nil {
		return s
	}
	var h syscall.Handle
	if syscall.RegOpenKeyEx(syscall.HKEY_CURRENT_USER, key, 0, syscall.KEY_QUERY_VALUE, &h) != nil {
		return s
	}
	defer syscall.RegCloseKey(h)
	// The name is language[-script]-REGION, with a sort order after "_".
	locale, _, _ := strings.Cut(value(h, "LocaleName"), "_")
	if parts := strings.Split(locale, "-"); len(parts) > 1 {
		s.Territory = parts[len(parts)-1]
	}
	// iMeasure: 0 metric, 1 US.
	if value(h, "iMeasure") == "1" {
		s.Units = US
	}
	return s
}

// value reads a short string value, "" when it is not there.
func value(h syscall.Handle, name string) string {
	n, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return ""
	}
	var buf [172]byte // LOCALE_NAME_MAX_LENGTH is 85 UTF-16 units
	var kind uint32
	size := uint32(len(buf))
	if syscall.RegQueryValueEx(h, n, nil, &kind, &buf[0], &size) != nil || kind != syscall.REG_SZ || size > uint32(len(buf)) {
		return ""
	}
	var units []uint16
	for i := 0; i+1 < int(size); i += 2 {
		if u := uint16(buf[i]) | uint16(buf[i+1])<<8; u != 0 {
			units = append(units, u)
		}
	}
	return string(utf16.Decode(units))
}
