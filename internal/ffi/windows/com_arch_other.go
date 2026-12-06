//go:build windows && !arm64

package windows

// isARM64 selects the arm64 call stubs.
const isARM64 = false
