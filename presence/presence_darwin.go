//go:build darwin && !ios && (amd64 || arm64)

package presence

import (
	"context"
	"encoding/binary"
	"fmt"
	"time"

	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
)

// LAPolicy (LocalAuthentication, LAContext.h).
const (
	policyBiometrics = 1 // LAPolicyDeviceOwnerAuthenticationWithBiometrics
	policyOwner      = 2 // LAPolicyDeviceOwnerAuthentication: or the password
)

func policy(o Options) uintptr {
	if o.DeviceCredential {
		return policyOwner
	}
	return policyBiometrics
}

// resultOf maps an LAError code (LAError.h, LAPublicDefines.h).
func resultOf(code int) Result {
	switch code {
	case -1: // authenticationFailed
		return Failed
	case -2, -3, -4, -9: // userCancel, userFallback, systemCancel, appCancel
		return Canceled
	case -5, -7: // passcodeNotSet, biometryNotEnrolled
		return NotEnrolled
	case -8: // biometryLockout
		return LockedOut
	}
	// biometryNotAvailable, invalidContext, notInteractive and the rest.
	return NotAvailable
}

func newContext() (ns.ID, error) {
	if err := ns.LoadFramework("LocalAuthentication"); err != nil {
		return 0, fmt.Errorf("presence: %w", err)
	}
	var c ns.ID
	ns.Pool(func() { c = ns.New("LAContext") })
	if c == 0 {
		return 0, fmt.Errorf("presence: no LAContext")
	}
	return c, nil
}

func can(o Options) (result Result, err error) {
	c, err := newContext()
	if err != nil {
		return NotAvailable, err
	}
	defer ns.Release(c)
	ns.Pool(func() {
		out := make([]byte, 8) // NSError **
		ns.Buffer(out, func(p uintptr) {
			if ns.Bool(c, "canEvaluatePolicy:error:", policy(o), p) {
				result = Available
				return
			}
			if e := ns.ID(binary.LittleEndian.Uint64(out)); e != 0 {
				result = resultOf(int(int64(ns.Send(e, "code"))))
			}
		})
	})
	return result, nil
}

func confirm(ctx context.Context, reason string, o Options) (Result, error) {
	c, err := newContext()
	if err != nil {
		return NotAvailable, err
	}
	defer ns.Release(c)
	return evaluate(ctx, c, reason, o)
}

// evaluate runs the prompt of one LAContext and waits for its reply block,
// which arrives on a queue of the system's.
func evaluate(ctx context.Context, c ns.ID, reason string, o Options) (Result, error) {
	reply, err := ns.NewCapture(true)
	if err != nil {
		return NotAvailable, fmt.Errorf("presence: %w", err)
	}
	ns.Pool(func() {
		ns.Send(c, "evaluatePolicy:localizedReason:reply:", policy(o), ns.String(reason), reply.Block())
	})
	ok, failure, err := reply.Wait(ctx, nil)
	if err != nil {
		// invalidate takes the prompt down and has the reply called.
		ns.Pool(func() { ns.Send(c, "invalidate") })
		limit, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if _, late, werr := reply.Wait(limit, nil); werr == nil {
			ns.Release(late)
		}
		return NotAvailable, err
	}
	defer ns.Release(failure)
	if ok != 0 {
		return Confirmed, nil
	}
	if failure == 0 {
		return Failed, nil
	}
	return resultOf(int(int64(ns.Send(failure, "code")))), nil
}
