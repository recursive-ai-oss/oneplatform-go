//go:build !linux || android

package oneplatform

import "recursiveai.org/go/oneplatform/appearance"

// localLook is what is known of the appearance without asking the system.
func localLook() appearance.Settings { return appearance.Settings{} }
