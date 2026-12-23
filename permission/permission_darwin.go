//go:build darwin && !ios && (amd64 || arm64)

package permission

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
	"recursiveai.org/go/oneplatform/internal/macmain"
)

// AVMediaType values, and the Info.plist keys that must say why a bundle uses
// a capability.
var (
	media   = map[Kind]string{Camera: "vide", Microphone: "soun"}
	reasons = map[Kind]string{Camera: "NSCameraUsageDescription", Microphone: "NSMicrophoneUsageDescription",
		Location: "NSLocationWhenInUseUsageDescription"}
	frameworkNames = map[Kind]string{Camera: "AVFoundation", Microphone: "AVFoundation", Location: "CoreLocation",
		Notifications: "UserNotifications"}
)

// ignored is a completion block that does nothing: the answer is read from the
// status, which needs no block of a matching signature.
var ignored = sync.OnceValues(func() (uintptr, error) { return ns.NewBlock(func(*ns.Call) {}) })

// manager is the location manager that asked; it must outlive the prompt.
// Only the main thread touches it.
var manager ns.ID

func unavailable(k Kind, why string) error {
	return fmt.Errorf("%w: %v on macOS needs %s", ErrUnavailable, k, why)
}

// bundle reports whether the program runs from an application bundle, and if so
// whether its Info.plist has the key.
func bundle(key string) (bundled, has bool) {
	b := ns.Send(ns.Class("NSBundle"), "mainBundle")
	path, err := ns.GoString(ns.Send(b, "bundlePath"), 4096)
	if err != nil || !strings.HasSuffix(path, ".app") || ns.Send(b, "bundleIdentifier") == 0 {
		return false, false
	}
	return true, key != "" && ns.Send(b, "objectForInfoDictionaryKey:", ns.String(key)) != 0
}

// onMain runs fn on the main thread with the framework of k loaded.
func onMain(ctx context.Context, k Kind, fn func() error) error {
	if err := ns.Load(); err != nil {
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	if err := ns.LoadFramework(frameworkNames[k]); err != nil {
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	var failed error
	if err := macmain.OnMain(ctx, func() { failed = fn() }); err != nil {
		return err
	}
	return failed
}

// capture translates an AVAuthorizationStatus, which CLAuthorizationStatus and
// UNAuthorizationStatus number differently.
func capture(v int) Status {
	switch v {
	case 1:
		return Restricted
	case 2:
		return Denied
	case 3:
		return Granted
	}
	return NotDetermined
}

func locationStatus(v int) Status {
	if v >= 3 { // always, or while in use
		return Granted
	}
	return capture(v) // 0, 1 and 2 mean what they do there
}

func notificationStatus(v int) Status {
	switch {
	case v == 1:
		return Denied
	case v >= 2: // authorized, provisional, ephemeral
		return Granted
	}
	return NotDetermined
}

func check(ctx context.Context, k Kind) (Status, error) {
	if k == Notifications {
		return checkNotifications(ctx)
	}
	var status Status
	err := onMain(ctx, k, func() error {
		if k == Location {
			if manager == 0 {
				manager = ns.New("CLLocationManager")
			}
			status = locationStatus(int(int32(ns.Send(manager, "authorizationStatus"))))
			return nil
		}
		status = capture(int(int32(ns.Send(ns.Class("AVCaptureDevice"), "authorizationStatusForMediaType:", ns.String(media[k])))))
		return nil
	})
	return status, err
}

func checkNotifications(ctx context.Context) (Status, error) {
	var answer ns.Capture
	err := onMain(ctx, Notifications, func() error {
		// The notification center raises an exception, which would end the
		// process, for a program that is not in a bundle.
		if bundled, _ := bundle(""); !bundled {
			return unavailable(Notifications, "an application bundle")
		}
		var err error
		if answer, err = ns.NewErrorCapture(); err != nil {
			return err
		}
		center := ns.Send(ns.Class("UNUserNotificationCenter"), "currentNotificationCenter")
		ns.Send(center, "getNotificationSettingsWithCompletionHandler:", answer.Block())
		return nil
	})
	if err != nil {
		return NotDetermined, err
	}
	// The system answers on a queue of its own, so waiting here is safe.
	settings, _, err := answer.Wait(ctx, nil)
	if err != nil {
		return NotDetermined, err
	}
	defer ns.Release(ns.ID(settings))
	return notificationStatus(int(int32(ns.Send(ns.ID(settings), "authorizationStatus")))), nil
}

func request(ctx context.Context, k Kind) (Status, error) {
	status, err := check(ctx, k)
	if err != nil || status != NotDetermined {
		return status, err
	}
	err = onMain(ctx, k, func() error {
		// Asking without saying why ends the process.
		if bundled, has := bundle(reasons[k]); bundled && !has && k != Notifications {
			return unavailable(k, reasons[k]+" in Info.plist")
		}
		block, err := ignored()
		if err != nil {
			return err
		}
		switch k {
		case Location:
			ns.Send(manager, "requestWhenInUseAuthorization")
		case Notifications:
			center := ns.Send(ns.Class("UNUserNotificationCenter"), "currentNotificationCenter")
			// Badge, sound and alert.
			ns.Send(center, "requestAuthorizationWithOptions:completionHandler:", 1|2|4, block)
		default:
			ns.Send(ns.Class("AVCaptureDevice"), "requestAccessForMediaType:completionHandler:", ns.String(media[k]), block)
		}
		return nil
	})
	if err != nil {
		return NotDetermined, err
	}
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return NotDetermined, ctx.Err()
		case <-tick.C:
		}
		if status, err = check(ctx, k); err != nil || status != NotDetermined {
			return status, err
		}
	}
}
