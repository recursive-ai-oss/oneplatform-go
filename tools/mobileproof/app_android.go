//go:build android

package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"log"

	"recursiveai.org/go/oneplatform/internal/ffi/android"
)

const tag = "mobileproof"

var colours = [2][4]byte{{0x1e, 0x66, 0xf5, 0xff}, {0xf5, 0x7c, 0x00, 0xff}} // RGBA: blue, orange

func main() {
	var window, outBuffer uintptr
	taps := 0
	draw := func(u *android.UI) {
		if window == 0 {
			return
		}
		if outBuffer == 0 {
			outBuffer = u.Call("libc.so", "malloc", 48).R // ANativeWindow_Buffer
		}
		const rgba8888 = 1 // WINDOW_FORMAT_RGBA_8888
		u.Call("libandroid.so", "ANativeWindow_setBuffersGeometry", window, 0, 0, rgba8888)
		if u.Call("libandroid.so", "ANativeWindow_lock", window, outBuffer, 0).R != 0 {
			u.Log(tag, "cannot lock the window")
			return
		}
		// width, height, stride, format int32; void *bits.
		var b [24]byte
		u.Load(b[:], outBuffer)
		width := int(int32(binary.LittleEndian.Uint32(b[0:])))
		height := int(int32(binary.LittleEndian.Uint32(b[4:])))
		stride := int(int32(binary.LittleEndian.Uint32(b[8:])))
		bits := uintptr(binary.LittleEndian.Uint64(b[16:]))
		c := colours[taps%2]
		row := bytes.Repeat(c[:], width)
		for y := range height {
			u.Store(bits+uintptr(y*stride*4), row)
		}
		u.Call("libandroid.so", "ANativeWindow_unlockAndPost", window)
		u.Log(tag, fmt.Sprintf("drew %dx%d rgba %v", width, height, c))
	}

	go churn(func(line string) {
		android.Post(func(u *android.UI) { u.Log(tag, line) })
	})

	err := android.Run(func(u *android.UI, e android.Event) {
		switch e.Kind {
		case android.Create:
			u.Log(tag, "create "+describe())
		case android.WindowCreated, android.WindowResized, android.Redraw:
			window = e.Window
			u.Log(tag, e.Kind.String())
			draw(u)
		case android.WindowDestroyed:
			window = 0
			u.Log(tag, e.Kind.String())
		case android.Focus:
			u.Log(tag, fmt.Sprintf("focus %v", e.Focused))
		case android.Touch:
			if e.Action == android.ActionDown {
				taps++
				u.Log(tag, fmt.Sprintf("touch %d at %.0f,%.0f", taps, e.X, e.Y))
				draw(u)
			}
		default:
			u.Log(tag, e.Kind.String())
		}
	})
	log.Fatal(err)
}
