//go:build darwin && !ios && (amd64 || arm64)

package permission

import (
	"context"
	"errors"
	"os"
	"runtime"
	"testing"
	"time"
)

// AppKit's main thread is the one a program starts on.
func init() { runtime.LockOSThread() }

var (
	macStatus = map[Kind]Status{}
	macError  = map[Kind]error{}
)

// The statuses are read on the main thread, where no run loop has to turn.
// Reading one raises no prompt.
func TestMain(m *testing.M) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	for _, k := range []Kind{Camera, Microphone, Location, Notifications} {
		macStatus[k], macError[k] = Check(ctx, k)
	}
	cancel()
	os.Exit(m.Run())
}

func TestMacStatus(t *testing.T) {
	for _, k := range []Kind{Camera, Microphone, Location} {
		if err := macError[k]; err != nil {
			t.Error(k, err)
		}
		t.Log(k, macStatus[k])
	}
	// A test program is in no bundle, so it has no notification center.
	if !errors.Is(macError[Notifications], ErrUnavailable) {
		t.Error("notifications:", macError[Notifications])
	}
}
