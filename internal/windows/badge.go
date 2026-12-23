package windows

// badgeGlyphs are 3 by 5 digits and a plus sign, one row per three bits.
var badgeGlyphs = [11]uint16{
	0b111_101_101_101_111, 0b010_110_010_010_111, 0b111_001_111_100_111, 0b111_001_111_001_111,
	0b101_101_111_001_001, 0b111_100_111_001_111, 0b111_100_111_101_111, 0b111_001_001_001_001,
	0b111_101_111_101_111, 0b111_101_111_001_111, 0b000_010_111_010_000,
}

// badgeText is what a badge of n shows: the digit, or 9+ above nine.
func badgeText(n int) []int {
	if n > 9 {
		return []int{9, 10}
	}
	return []int{n}
}

// badgePixels draws a red disc with the number in white, size pixels square, as
// BGRA with straight alpha, top row first.
func badgePixels(n, size int) []byte {
	pix := make([]byte, size*size*4)
	// Coverage from 4 by 4 samples a pixel, in eighths of a pixel.
	r := 4 * size
	for y := range size {
		for x := range size {
			in := 0
			for sy := range 4 {
				for sx := range 4 {
					dx, dy := 8*x+2*sx+1-r, 8*y+2*sy+1-r
					if dx*dx+dy*dy <= r*r {
						in++
					}
				}
			}
			if in > 0 {
				copy(pix[4*(y*size+x):], []byte{0x23, 0x11, 0xe8, byte(in * 255 / 16)})
			}
		}
	}
	text := badgeText(n)
	cols := 4*len(text) - 1
	cell := max(1, size/(6+2*len(text)))
	left, top := (size-cols*cell)/2, (size-5*cell)/2
	for i, g := range text {
		for row := range 5 {
			for col := range 3 {
				if badgeGlyphs[g]&(1<<(14-3*row-col)) == 0 {
					continue
				}
				for y := top + row*cell; y < top+(row+1)*cell; y++ {
					for x := left + (4*i+col)*cell; x < left+(4*i+col+1)*cell; x++ {
						if x >= 0 && y >= 0 && x < size && y < size {
							copy(pix[4*(y*size+x):], []byte{255, 255, 255, 255})
						}
					}
				}
			}
		}
	}
	return pix
}
