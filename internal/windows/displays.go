//go:build windows

package windows

import (
	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/placement"

	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

// Messages that may mean the monitors are no longer what they were
// (https://learn.microsoft.com/windows/win32/gdi/wm-displaychange,
// https://learn.microsoft.com/windows/win32/winmsg/wm-settingchange).
const (
	wmDisplayChange = 0x007E
	wmSettingChange = 0x001A
)

// Displays returns every monitor, the primary first, in physical pixels.
func (b *be) Displays() []backend.Display {
	var out []backend.Display
	b.do(func() { out = displays() })
	return out
}

func displays() []backend.Display {
	rect := func(r w32.Rect) placement.Rect {
		return placement.Rect{X: int(r.Left), Y: int(r.Top), Width: r.W(), Height: r.H()}
	}
	var out []backend.Display
	for _, m := range w32.Monitors() {
		out = append(out, backend.Display{Name: m.Name, Bounds: rect(m.Bounds), WorkArea: rect(m.Work),
			Scale: float32(m.DPI) / 96, Primary: m.Primary})
	}
	backend.NameDisplays(out)
	return out
}

// checkDisplays reports a change of the monitors once, however many messages
// announce it. Called on the loop thread.
func (b *be) checkDisplays() {
	if b.watch.Changed(displays()) {
		b.emit(event.DisplaysChanged{})
	}
}
