//go:build windows

package windows

import (
	"recursiveai.org/go/oneplatform/appearance"

	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

// The messages after which the appearance may differ, besides WM_SETTINGCHANGE
// (https://learn.microsoft.com/windows/win32/winmsg/wm-themechanged,
// .../gdi/wm-syscolorchange and .../dwm/wm-dwmcolorizationcolorchanged).
const (
	wmSysColorChange     = 0x0015
	wmThemeChanged       = 0x031A
	wmColorizationChange = 0x0320
)

// WatchAppearance returns the appearance settings and calls changed, on the
// loop thread, whenever a message says they differ.
func (b *be) WatchAppearance(changed func(appearance.Settings)) (appearance.Settings, string) {
	var now appearance.Settings
	b.do(func() {
		now = readLook().settings()
		b.look, b.lookChanged = now, changed
	})
	return now, "Windows settings"
}

// checkLook reads the settings again. Called on the loop thread.
func (b *be) checkLook() {
	if b.lookChanged == nil {
		return
	}
	if s := readLook().settings(); s != b.look {
		b.look = s
		b.lookChanged(s)
	}
}

func readLook() look {
	const themes = `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`
	dword := func(key, name string) int64 {
		if v, ok := w32.RegGetDWORD(key, name); ok {
			return int64(v)
		}
		return -1
	}
	l := look{
		lightTheme:   dword(themes, "AppsUseLightTheme"),
		transparency: dword(themes, "EnableTransparency"),
		textScale:    dword(`Software\Microsoft\Accessibility`, "TextScaleFactor"),
		highContrast: w32.HighContrast(),
		colorization: -1,
		// SM_MOUSEPRESENT and SM_MAXIMUMTOUCHES.
		mouse: w32.GetSystemMetrics(19) != 0,
		touch: w32.GetSystemMetrics(95) > 0,
	}
	if on, ok := w32.ClientAreaAnimation(); ok {
		l.animationsOff = !on
	}
	if c, ok := w32.ColorizationColor(); ok {
		l.colorization = int64(c)
	}
	if l.highContrast {
		// COLOR_WINDOW, WINDOWTEXT, HOTLIGHT, GRAYTEXT, HIGHLIGHT,
		// HIGHLIGHTTEXT, BTNFACE and BTNTEXT.
		for i, index := range [...]int{5, 8, 26, 17, 13, 14, 15, 18} {
			l.sys[i] = w32.SysColor(index)
		}
	}
	return l
}
