//go:build linux

package linux

import (
	"os"
	"strconv"

	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/internal/linux/xcursor"
	"recursiveai.org/go/oneplatform/internal/x11"
)

// cursorShapes are the CSS keywords themes know the shapes by.
var cursorShapes = map[backend.Cursor]string{
	backend.CursorDefault: "default", backend.CursorText: "text", backend.CursorPointer: "pointer",
	backend.CursorCrosshair: "crosshair", backend.CursorMove: "move", backend.CursorWait: "wait",
	backend.CursorNotAllowed: "not-allowed", backend.CursorResizeEW: "ew-resize", backend.CursorResizeNS: "ns-resize",
	backend.CursorResizeNESW: "nesw-resize", backend.CursorResizeNWSE: "nwse-resize",
	backend.CursorContextMenu: "context-menu", backend.CursorHelp: "help", backend.CursorProgress: "progress",
	backend.CursorCell: "cell", backend.CursorVerticalText: "vertical-text", backend.CursorAlias: "alias",
	backend.CursorCopy: "copy", backend.CursorNoDrop: "no-drop", backend.CursorGrab: "grab",
	backend.CursorGrabbing: "grabbing", backend.CursorAllScroll: "all-scroll", backend.CursorColResize: "col-resize",
	backend.CursorRowResize: "row-resize", backend.CursorResizeN: "n-resize", backend.CursorResizeE: "e-resize",
	backend.CursorResizeS: "s-resize", backend.CursorResizeW: "w-resize", backend.CursorResizeNE: "ne-resize",
	backend.CursorResizeNW: "nw-resize", backend.CursorResizeSE: "se-resize", backend.CursorResizeSW: "sw-resize",
	backend.CursorZoomIn: "zoom-in", backend.CursorZoomOut: "zoom-out",
}

// cursorFor returns the server cursor of a shape at a window's scale, made
// once: from the user's theme, else a glyph of the core cursor font.
func (b *x11Backend) cursorFor(c backend.Cursor, scale float32) x11.Cursor {
	size, err := strconv.Atoi(os.Getenv("XCURSOR_SIZE"))
	if err != nil || size < 1 || size > 256 {
		size = int(24*max(scale, 1) + 0.5)
	}
	key := [2]int{int(c), size}
	if cur, ok := b.cursors[key]; ok {
		return cur
	}
	shape := cursorShapes[c]
	cur := b.themeCursor(shape, size)
	if cur == 0 {
		g, ok := glyphs[c]
		if !ok {
			g = 68
		}
		cur, shape = b.glyphCursor(g), glyphNames[g]
	}
	if b.xfixes != nil && cur != 0 {
		// Tools that watch the pointer know a cursor by its name.
		_ = b.xfixes.SetCursorName(cur, shape)
	}
	if b.cursors == nil {
		b.cursors = map[[2]int]x11.Cursor{}
	}
	b.cursors[key] = cur
	return cur
}

func (b *x11Backend) themeCursor(shape string, size int) x11.Cursor {
	if b.render == nil || shape == "" {
		return 0
	}
	if b.theme == nil {
		t := xcursor.FromEnv()
		b.theme = &t
	}
	img, ok := b.theme.Load(shape, size)
	if !ok {
		return 0
	}
	id, err := b.c.NewID()
	if err != nil {
		return 0
	}
	if b.render.CreateCursor(x11.Cursor(id), b.root, img.Pix, uint16(img.Width), uint16(img.Height), uint16(img.HotX), uint16(img.HotY)) != nil {
		return 0
	}
	return x11.Cursor(id)
}
