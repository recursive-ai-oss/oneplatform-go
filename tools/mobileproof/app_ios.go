//go:build ios

package main

import (
	"log"

	"recursiveai.org/go/oneplatform/internal/ffi/ios"
)

var colours = [2][3]float64{{0x1e, 0x66, 0xf5}, {0xf5, 0x7c, 0x00}} // blue, orange

func main() {
	logger := log.New(log.Writer(), "mobileproof: ", log.Lmicroseconds)
	taps := 0
	fill := func(u *ios.UI, view uintptr) {
		c := colours[taps%2]
		colour := u.SendFloats(u.Class("UIColor"), "colorWithRed:green:blue:alpha:", c[0]/255, c[1]/255, c[2]/255, 1).R
		u.Send(view, "setBackgroundColor:", colour)
		logger.Printf("filled with rgb %v", c)
	}
	logger.Print("start " + describe())
	go churn(func(line string) {
		ios.Post(func(*ios.UI) { logger.Print(line) })
	})
	err := ios.Run(func(u *ios.UI, e ios.Event) {
		switch e.Kind {
		case ios.WindowCreated:
			logger.Print(e.Kind)
			fill(u, e.View)
		case ios.Touch:
			taps++
			logger.Printf("touch %d at %.0f,%.0f", taps, e.X, e.Y)
			fill(u, e.View)
		default:
			logger.Print(e.Kind)
		}
	})
	logger.Fatal(err)
}
