//go:build ios && (amd64 || arm64)

package ios

import (
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"runtime"
	"sync"
	"syscall"
	_ "unsafe" // for go:linkname

	"recursiveai.org/go/oneplatform/internal/ffi/mobile"
)

//go:cgo_import_dynamic ios_dlsym dlsym "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic ios_read read "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic ios_write write "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic _ _ "/usr/lib/libobjc.A.dylib"
//go:cgo_import_dynamic _ _ "/System/Library/Frameworks/Foundation.framework/Foundation"
//go:cgo_import_dynamic _ _ "/System/Library/Frameworks/UIKit.framework/UIKit"

// syscall.syscall calls the C function at fn on the system stack, with the
// goroutine marked as being in a system call.
//
//go:linkname cCall syscall.syscall
func cCall(fn, a1, a2, a3 uintptr) (r1, r2 uintptr, err syscall.Errno)

var (
	eventPipe [2]int32 // main thread to Go
	cmdPipe   [2]int32 // Go to main thread
)

const (
	messageSize = mobile.MessageSize
	commandSize = mobile.CommandSize
)

// Callback kinds, in the order of the assembly stubs.
const (
	cbStart      = iota // the loop on the main thread is ready
	cbLaunched          // application:didFinishLaunchingWithOptions:
	cbConnect           // scene:willConnectToSession:options:
	cbBackground        // sceneDidEnterBackground:
	cbForeground        // sceneWillEnterForeground:
	cbActive            // sceneDidBecomeActive:
	cbResign            // sceneWillResignActive:
	cbTouchBegan        // touchesBegan:withEvent:
	cbPosted            // the wake pipe is readable
	numCallbacks
)

//go:noescape
func stubs(dst *[numCallbacks]uintptr)

//go:noescape
func loadMem(dst []byte, src uintptr)

//go:noescape
func storeMem(dst uintptr, src []byte)

func dlsymAddr() uintptr

// mainLoopAddr is the C function that runs on the main thread.
func mainLoopAddr() uintptr

// mallocName is the address of the NUL-terminated string "malloc" in
// read-only memory: the one C string needed before there is any C memory to
// build strings in.
func mallocName() uintptr

// UIKit must run on the process's first thread, which runs package
// initialization and main.main.
func init() { runtime.LockOSThread() }

// Kind says what happened to the application.
type Kind int

// Event kinds. All of them are delivered on the main thread.
const (
	Launched      Kind = iota // the application finished launching
	WindowCreated             // View fills a new, not yet visible window
	Background                // the scene entered the background
	Foreground                // the scene is about to return to the foreground
	Active                    // the scene became active
	Inactive                  // the scene is about to stop being active
	Touch                     // a finger touched View
)

var kindNames = [...]string{"launched", "window-created", "background", "foreground", "active", "inactive", "touch"}

// String returns a short lower-case name.
func (k Kind) String() string {
	if k < 0 || int(k) >= len(kindNames) {
		return fmt.Sprintf("kind(%d)", int(k))
	}
	return kindNames[k]
}

// Event is one thing that happened.
type Event struct {
	Kind Kind
	// View is the UIView of WindowCreated and Touch events.
	View uintptr
	// X and Y are a touch's position in View, in points.
	X, Y float64
}

// UI gives access to the main thread. It is valid only inside the handler or a
// function passed to Post, on the goroutine that runs them.
type UI struct {
	port    *mobile.Port
	handle  func(*UI, Event)
	syms    map[string]uintptr
	scratch uintptr
	stubs   [numCallbacks]uintptr
	windows []uintptr // retained UIWindows
}

const scratchSize = 4096

// Used by the assembly only.
var _ = []any{&eventPipe, &cmdPipe, messageSize, commandSize}

// rtldDefault is RTLD_DEFAULT of dlfcn.h: search every loaded image.
const rtldDefault = ^uintptr(1) // -2

var (
	postMu sync.Mutex
	posted []func(*UI)
	wakeW  int
	wakeR  int
)

// Post runs f on the main thread. It is safe to call from any goroutine, and
// before Run; it does not wait for f.
func Post(f func(*UI)) {
	postMu.Lock()
	defer postMu.Unlock()
	posted = append(posted, f)
	if wakeW != 0 {
		// Non-blocking: if the pipe is full a wake-up is already pending.
		_, _ = syscall.Write(wakeW, []byte{0})
	}
}

// Run starts UIKit's application loop on the main thread and serves it: handle
// is called for every event on a single goroutine while the main thread waits.
// It must be called from main.main. UIApplicationMain never returns, so Run
// returns only if the program cannot start.
func Run(handle func(*UI, Event)) error {
	var ev, cmd, wake [2]int
	for _, p := range []*[2]int{&ev, &cmd, &wake} {
		if err := syscall.Pipe(p[:]); err != nil {
			return fmt.Errorf("ios: %w", err)
		}
	}
	for _, fd := range wake {
		if err := syscall.SetNonblock(fd, true); err != nil {
			return fmt.Errorf("ios: %w", err)
		}
	}
	eventPipe = [2]int32{int32(ev[0]), int32(ev[1])}
	cmdPipe = [2]int32{int32(cmd[0]), int32(cmd[1])}
	postMu.Lock()
	wakeR, wakeW = wake[0], wake[1]
	postMu.Unlock()

	ui := &UI{handle: handle, syms: map[string]uintptr{}}
	stubs(&ui.stubs)
	ui.port = mobile.NewPort(os.NewFile(uintptr(ev[0]), "events"), os.NewFile(uintptr(cmd[1]), "commands"), ui.callback)
	done := make(chan error, 1)
	go func() { done <- ui.port.Serve() }()
	cCall(mainLoopAddr(), 0, 0, 0)
	return <-done
}

func (u *UI) callback(e mobile.Event) uintptr {
	switch e.Kind {
	case cbStart:
		u.launch()
	case cbLaunched:
		u.listen()
		u.handle(u, Event{Kind: Launched})
		return 1 // YES
	case cbConnect:
		u.connect(e.Args[2])
	case cbBackground:
		u.handle(u, Event{Kind: Background})
	case cbForeground:
		u.handle(u, Event{Kind: Foreground})
	case cbActive:
		u.handle(u, Event{Kind: Active})
	case cbResign:
		u.handle(u, Event{Kind: Inactive})
	case cbTouchBegan:
		self, touches := e.Args[0], e.Args[2]
		touch := u.Send(touches, "anyObject").R
		p := u.Send(touch, "locationInView:", self)
		u.handle(u, Event{Kind: Touch, View: self, X: p.F0, Y: p.F1})
	case cbPosted:
		var b [64]byte
		_, _ = syscall.Read(wakeR, b[:])
		postMu.Lock()
		run := posted
		posted = nil
		postMu.Unlock()
		for _, f := range run {
			f(u)
		}
	}
	return 0
}

// launch registers the delegate and view classes and enters
// UIApplicationMain, from inside which every later callback arrives.
func (u *UI) launch() {
	u.Call("objc_autoreleasePoolPush")
	u.class("OneAppDelegate", "UIResponder", "UIApplicationDelegate",
		method{"application:didFinishLaunchingWithOptions:", cbLaunched, "B@:@@"})
	// Info.plist names OneSceneDelegate.
	u.class("OneSceneDelegate", "UIResponder", "UIWindowSceneDelegate",
		method{"scene:willConnectToSession:options:", cbConnect, "v@:@@@"},
		method{"sceneDidEnterBackground:", cbBackground, "v@:@"},
		method{"sceneWillEnterForeground:", cbForeground, "v@:@"},
		method{"sceneDidBecomeActive:", cbActive, "v@:@"},
		method{"sceneWillResignActive:", cbResign, "v@:@"})
	u.class("OneView", "UIView", "",
		method{"touchesBegan:withEvent:", cbTouchBegan, "v@:@@"})

	name := u.String("app")
	argv := u.Call("calloc", 2, 8).R
	var p [8]byte
	binary.LittleEndian.PutUint64(p[:], uint64(u.Send(name, "UTF8String").R))
	u.Store(argv, p[:])
	u.Call("UIApplicationMain", 1, argv, 0, u.String("OneAppDelegate"))
}

type method struct {
	sel   string
	kind  int
	types string // Objective-C type encoding
}

func (u *UI) class(name, super, protocol string, methods ...method) {
	superclass := u.Class(super)
	c := u.Call("objc_allocateClassPair", superclass, u.cstring(name), 0).R
	if c == 0 {
		panic("ios: cannot create class " + name)
	}
	for _, m := range methods {
		sel := u.selector(m.sel)
		u.Call("class_addMethod", c, sel, u.stubs[m.kind], u.cstring(m.types))
	}
	if protocol != "" {
		if p := u.Call("objc_getProtocol", u.cstring(protocol)).R; p != 0 {
			u.Call("class_addProtocol", c, p)
		}
	}
	u.Call("objc_registerClassPair", c)
}

// listen wakes the main dispatch queue when Post writes to the wake pipe.
func (u *UI) listen() {
	kind := u.sym("_dispatch_source_type_read")
	queue := u.sym("_dispatch_main_q")
	source := u.Call("dispatch_source_create", kind, uintptr(wakeR), 0, queue).R
	if source == 0 {
		panic("ios: cannot create a dispatch source")
	}
	u.Call("dispatch_source_set_event_handler_f", source, u.stubs[cbPosted])
	u.Call("dispatch_resume", source)
	postMu.Lock()
	_, _ = syscall.Write(wakeW, []byte{0}) // run what was posted before now
	postMu.Unlock()
}

// connect makes the window of a new scene, with a OneView filling it.
func (u *UI) connect(scene uintptr) {
	window := u.Send(u.Send(u.Class("UIWindow"), "alloc").R, "initWithWindowScene:", scene).R
	controller := u.Send(u.Class("UIViewController"), "new").R
	view := u.Send(u.Class("OneView"), "new").R
	u.Send(controller, "setView:", view)
	u.Send(window, "setRootViewController:", controller)
	u.windows = append(u.windows, window) // alloc keeps it retained
	u.handle(u, Event{Kind: WindowCreated, View: view})
	u.Send(window, "makeKeyAndVisible")
}

// sym returns the address of a C function or object in the loaded images. It
// panics if there is none: the names are fixed by the program, not by input.
func (u *UI) sym(name string) uintptr {
	if a := u.syms[name]; a != 0 {
		return a
	}
	a := u.port.Call(dlsymAddr(), []uintptr{rtldDefault, u.symbolName(name)}, nil).R
	if a == 0 {
		panic("ios: no symbol " + name)
	}
	u.syms[name] = a
	return a
}

// Call calls a C function on the main thread with up to eight integer or
// pointer arguments. The function must not be variadic.
func (u *UI) Call(name string, args ...uintptr) mobile.Value {
	return u.port.Call(u.sym(name), args, nil)
}

// Class returns the Objective-C class called name.
func (u *UI) Class(name string) uintptr {
	// Resolve first: resolving uses the same buffer as the string.
	get := u.sym("objc_getClass")
	c := u.port.Call(get, []uintptr{u.cstring(name)}, nil).R
	if c == 0 {
		panic("ios: no class " + name)
	}
	return c
}

func (u *UI) selector(name string) uintptr {
	register := u.sym("sel_registerName")
	return u.port.Call(register, []uintptr{u.cstring(name)}, nil).R
}

// Send sends an Objective-C message with up to six integer or pointer
// arguments. It must not be used for methods returning structures other than a
// pair of doubles such as CGPoint, which is in F0 and F1.
func (u *UI) Send(receiver uintptr, sel string, args ...uintptr) mobile.Value {
	send := u.sym("objc_msgSend")
	s := u.selector(sel)
	return u.port.Call(send, append([]uintptr{receiver, s}, args...), nil)
}

// SendFloats is Send for a method whose arguments are all doubles.
func (u *UI) SendFloats(receiver uintptr, sel string, args ...float64) mobile.Value {
	send := u.sym("objc_msgSend")
	s := u.selector(sel)
	for _, a := range args {
		if math.IsNaN(a) {
			panic("ios: NaN argument")
		}
	}
	return u.port.Call(send, []uintptr{receiver, s}, args)
}

// String returns an autoreleased NSString holding s, cut at 4095 bytes.
func (u *UI) String(s string) uintptr {
	c := u.Class("NSString")
	send := u.sym("objc_msgSend")
	sel := u.selector("stringWithUTF8String:")
	return u.port.Call(send, []uintptr{c, sel, u.cstring(s)}, nil).R
}

func (u *UI) buffer() uintptr {
	if u.scratch == 0 {
		malloc := u.port.Call(dlsymAddr(), []uintptr{rtldDefault, mallocName()}, nil).R
		u.scratch = u.port.Call(malloc, []uintptr{2 * scratchSize}, nil).R
		if u.scratch == 0 {
			panic("ios: out of memory")
		}
	}
	return u.scratch
}

// cstring puts s, cut at 4095 bytes, in the scratch buffer as a NUL-terminated
// string: an argument of the next call.
func (u *UI) cstring(s string) uintptr { return u.put(u.buffer(), s) }

// symbolName is cstring for the names sym looks up. They have their own space,
// so that looking a function up never disturbs the call's arguments.
func (u *UI) symbolName(s string) uintptr { return u.put(u.buffer()+scratchSize, s) }

func (u *UI) put(at uintptr, s string) uintptr {
	if len(s) > scratchSize-1 {
		s = s[:scratchSize-1]
	}
	storeMem(at, append([]byte(s), 0))
	return at
}

// Load copies len(dst) bytes of C memory at src into dst.
func (u *UI) Load(dst []byte, src uintptr) {
	if len(dst) > 0 {
		loadMem(dst, src)
	}
}

// Store copies src into C memory at dst.
func (u *UI) Store(dst uintptr, src []byte) {
	if len(src) > 0 {
		storeMem(dst, src)
	}
}
