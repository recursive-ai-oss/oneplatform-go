package permission

import (
	"context"
	"strings"

	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

// The capabilities of the consent store Windows keeps its privacy switches in.
// Notifications have no switch there.
var capabilities = map[Kind]string{Camera: "webcam", Microphone: "microphone", Location: "location"}

// readValue is replaced by tests.
var readValue = w32.RegReadString

func check(_ context.Context, k Kind) (Status, error) {
	name, ok := capabilities[k]
	if !ok {
		return Granted, nil
	}
	key := `Software\Microsoft\Windows\CurrentVersion\CapabilityAccessManager\ConsentStore\` + name
	// The second key is the switch for desktop programs that are not packaged.
	for _, key := range []string{key, key + `\NonPackaged`} {
		if v, ok := readValue(key, "Value"); ok && strings.EqualFold(v, "Deny") {
			return Denied, nil
		}
	}
	return Granted, nil
}

// Windows gives a program that is not packaged no way to raise a prompt.
func request(ctx context.Context, k Kind) (Status, error) { return check(ctx, k) }
