//go:build !android && !ios

package main

import "log"

func main() {
	_ = churn // used on the phones
	log.Fatal("mobileproof runs on Android and iOS only, not " + describe())
}
