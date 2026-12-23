//go:build (darwin && !ios && (amd64 || arm64)) || windows

package media

// The other matrices a stream may state (ITU-R BT.2020 and SMPTE 240M).
var (
	bt2020 = colorMatrix{0.2627, 0.0593}
	st240m = colorMatrix{0.212, 0.087}
)

// defaultMatrix is what a stream that states none is taken to use.
func defaultMatrix(height int) colorMatrix {
	if height < 720 {
		return bt601
	}
	return bt709
}
