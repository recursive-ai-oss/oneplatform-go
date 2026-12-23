//go:build darwin && !ios && (amd64 || arm64)

// Package macmain runs work on the main thread of a macOS program. It stands
// apart from the window backend so that services can use it without one.
package macmain

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"

	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
)

// Work handed to the main thread by other goroutines.
var (
	mainMu     sync.Mutex
	mainQueue  []func()
	mainOnce   sync.Once
	mainTarget ns.ID
	mainModes  ns.ID
	mainErr    error
)

func mainSetup() {
	if mainErr = ns.Load(); mainErr != nil {
		return
	}
	_, mainErr = ns.NewClass("OnePlatformMainQueue", "NSObject", nil, []ns.Method{
		{Sel: "drain", Types: "v@:", Do: func(*ns.Call) {
			mainMu.Lock()
			fns := mainQueue
			mainQueue = nil
			mainMu.Unlock()
			for _, fn := range fns {
				fn()
			}
		}},
	})
	if mainErr != nil {
		return
	}
	ns.Pool(func() {
		mainTarget = ns.New("OnePlatformMainQueue")
		// The loop's ordinary mode and those of menu tracking and modal panels,
		// named one by one: a selector queued for the common modes alone is not
		// performed by a run of the default mode.
		mainModes = ns.Retain(ns.Array(ns.String("kCFRunLoopDefaultMode"), ns.String("NSEventTrackingRunLoopMode"),
			ns.String("NSModalPanelRunLoopMode")))
	})
}

// OnMain runs fn on the main thread inside an autorelease pool: at once when
// the caller is there, else while the main thread next turns its run loop
// (App.Pump does). It returns after fn has run, or with ctx's error when ctx
// ends before fn started.
func OnMain(ctx context.Context, fn func()) error {
	if mainOnce.Do(mainSetup); mainErr != nil {
		return errors.Join(errors.New("darwin: no main-thread queue"), mainErr)
	}
	if ns.IsMainThread() {
		ns.Pool(fn)
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	var state atomic.Int32 // 0 waiting, 1 running, 2 given up
	done := make(chan struct{})
	mainMu.Lock()
	mainQueue = append(mainQueue, func() {
		if state.CompareAndSwap(0, 1) {
			defer close(done)
			ns.Pool(fn)
		}
	})
	mainMu.Unlock()
	ns.Pool(func() {
		ns.Send(mainTarget, "performSelectorOnMainThread:withObject:waitUntilDone:modes:", ns.Sel("drain"), 0, 0, mainModes)
	})
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		if state.CompareAndSwap(0, 2) {
			return ctx.Err()
		}
		<-done
		return nil
	}
}
