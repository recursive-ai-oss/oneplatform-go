//go:build android && (amd64 || arm64)

package android

import (
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"sync"
	"syscall"

	"recursiveai.org/go/oneplatform/internal/ffi/mobile"
)

// The build tool gives each of these a relocation, so the Android dynamic
// linker fills them when it loads the library: dlopen and dlsym from libdl.so,
// pthread_create and environ from libc.so.
var (
	cimp_dlopen         uintptr
	cimp_dlsym          uintptr
	cimp_pthread_create uintptr
	cimp_environ        uintptr
)

// Set up by the assembly on the main thread before the runtime starts.
var (
	started   uint32
	eventPipe [2]int32 // main thread to Go
	cmdPipe   [2]int32 // Go to main thread
	wakePipe  [2]int32 // any goroutine to the main thread's looper
	// Signal dispositions as they were before the runtime started, and the
	// runtime's handlers, in the layout of the kernel's struct sigaction.
	oldActions [65][4]uintptr
	goHandlers [65]uintptr
	// argc, argv, the environment and the auxiliary vector the runtime
	// starts from, as a process would find them on its stack.
	argBlock [1024]uintptr
)

// Callback kinds, in the order of the assembly stubs.
const (
	cbCreate = iota
	cbStart
	cbResume
	cbPause
	cbStop
	cbDestroy
	cbFocus
	cbWindowCreated
	cbWindowResized
	cbRedraw
	cbWindowDestroyed
	cbInputCreated
	cbInputDestroyed
	cbConfigChanged
	cbLowMemory
	cbInput // looper: input queue readable
	cbWake  // looper: wake pipe readable
	numCallbacks
)

// The member of ANativeActivityCallbacks (android/native_activity.h) each
// callback is stored in.
var callbackSlot = [...]int{
	cbStart: 0, cbResume: 1, cbPause: 3, cbStop: 4, cbDestroy: 5, cbFocus: 6,
	cbWindowCreated: 7, cbWindowResized: 8, cbRedraw: 9, cbWindowDestroyed: 10,
	cbInputCreated: 11, cbInputDestroyed: 12, cbConfigChanged: 14, cbLowMemory: 15,
}

//go:noescape
func stubs(dst *[numCallbacks]uintptr)

//go:noescape
func loadMem(dst []byte, src uintptr)

//go:noescape
func storeMem(dst uintptr, src []byte)

func installSignals()

// The runtime has installed its handlers by the time packages are initialized.
// Put a dispatcher in front of them, so faults and signals on the platform's
// threads keep reaching the platform's handlers.
func init() {
	if started != 0 {
		installSignals()
	}
}

// Kind says what happened to the activity.
type Kind int

// Event kinds. All of them are delivered on the activity's main thread.
const (
	Create          Kind = iota // the activity was created, possibly again in the same process
	Start                       // onStart
	Resume                      // onResume
	Pause                       // onPause
	Stop                        // onStop
	Destroy                     // onDestroy; the process may live on
	Focus                       // the window gained or lost focus
	WindowCreated               // Window is ready for drawing
	WindowResized               // Window changed size
	Redraw                      // Window must be drawn before this callback returns
	WindowDestroyed             // Window is invalid once the handler returns
	ConfigChanged               // the device configuration changed
	LowMemory                   // the system is low on memory
	Touch                       // a motion event
)

var kindNames = [...]string{"create", "start", "resume", "pause", "stop", "destroy", "focus",
	"window-created", "window-resized", "redraw", "window-destroyed", "config-changed", "low-memory", "touch"}

// String returns a short lower-case name.
func (k Kind) String() string {
	if k < 0 || int(k) >= len(kindNames) {
		return fmt.Sprintf("kind(%d)", int(k))
	}
	return kindNames[k]
}

// Actions of a Touch event (android/input.h).
const (
	ActionDown   = 0
	ActionUp     = 1
	ActionMove   = 2
	ActionCancel = 3
)

// Event is one thing that happened.
type Event struct {
	Kind Kind
	// Window is the ANativeWindow of the window events.
	Window uintptr
	// Focused is set on a Focus event that gained focus.
	Focused bool
	// Action, X and Y describe a Touch event: the masked motion action and the
	// first pointer's position in window pixels.
	Action int
	X, Y   float32
}

// UI gives access to the activity's main thread. It is valid only inside the
// handler or a function passed to Post, on the goroutine that runs them.
type UI struct {
	port    *mobile.Port
	syms    map[string]uintptr
	libs    map[string]uintptr
	queue   uintptr // the attached AInputQueue
	scratch uintptr // C memory for strings and out parameters
}

const scratchSize = 4096

// Used by the assembly and by the dynamic linker only.
var _ = []any{&cimp_pthread_create, &cimp_environ, &oldActions, &goHandlers, &argBlock, messageSize, commandSize}

// The message sizes, for the assembly.
const (
	messageSize = mobile.MessageSize
	commandSize = mobile.CommandSize
)

var (
	postMu sync.Mutex
	posted []func(*UI)
)

// Post runs f on the activity's main thread. It is safe to call from any
// goroutine, and before Run; it does not wait for f.
func Post(f func(*UI)) {
	postMu.Lock()
	posted = append(posted, f)
	postMu.Unlock()
	if wakePipe[1] != 0 {
		// The pipe is non-blocking: if it is full a wake-up is already pending.
		_, _ = syscall.Write(int(wakePipe[1]), []byte{0})
	}
}

// Run serves the activity: handle is called for every event on the goroutine
// that called Run, while the main thread waits. It must be called from
// main.main, which runs because the system created the activity, and handle
// should return promptly: the system stops an app whose main thread stalls.
// Run returns only if the connection to the main thread fails.
func Run(handle func(*UI, Event)) error {
	if started == 0 {
		return fmt.Errorf("android: not started by NativeActivity")
	}
	events := os.NewFile(uintptr(eventPipe[0]), "events")
	commands := os.NewFile(uintptr(cmdPipe[1]), "commands")
	ui := &UI{syms: map[string]uintptr{}, libs: map[string]uintptr{}}
	ui.port = mobile.NewPort(events, commands, func(e mobile.Event) uintptr {
		return ui.callback(e, handle)
	})
	return ui.port.Serve()
}

func (u *UI) callback(e mobile.Event, handle func(*UI, Event)) uintptr {
	ev := func(k Kind) Event { return Event{Kind: k, Window: e.Args[1]} }
	switch e.Kind {
	case cbCreate:
		u.create(e.Args[0])
		handle(u, Event{Kind: Create})
	case cbStart, cbResume, cbPause, cbStop, cbDestroy:
		handle(u, Event{Kind: Start + Kind(e.Kind-cbStart)})
	case cbFocus:
		handle(u, Event{Kind: Focus, Focused: e.Args[1] != 0})
	case cbWindowCreated:
		handle(u, ev(WindowCreated))
	case cbWindowResized:
		handle(u, ev(WindowResized))
	case cbRedraw:
		handle(u, ev(Redraw))
	case cbWindowDestroyed:
		handle(u, ev(WindowDestroyed))
	case cbInputCreated:
		u.queue = e.Args[1]
		cb := u.stubTable()
		u.Call("libandroid.so", "AInputQueue_attachLooper", u.queue, u.looper(), pollCallback(), cb[cbInput], 0)
	case cbInputDestroyed:
		u.Call("libandroid.so", "AInputQueue_detachLooper", e.Args[1])
		u.queue = 0
	case cbConfigChanged:
		handle(u, Event{Kind: ConfigChanged})
	case cbLowMemory:
		handle(u, Event{Kind: LowMemory})
	case cbInput:
		u.input(handle)
		return 1 // keep the looper callback registered
	case cbWake:
		var b [64]byte
		_, _ = syscall.Read(int(wakePipe[0]), b[:])
		postMu.Lock()
		run := posted
		posted = nil
		postMu.Unlock()
		for _, f := range run {
			f(u)
		}
		return 1
	}
	return 0
}

// pollCallback is ALOOPER_POLL_CALLBACK (-2, android/looper.h).
func pollCallback() uintptr { return ^uintptr(1) }

func (u *UI) stubTable() *[numCallbacks]uintptr {
	var t [numCallbacks]uintptr
	stubs(&t)
	return &t
}

func (u *UI) looper() uintptr { return u.Call("libandroid.so", "ALooper_forThread").R }

// create registers the callbacks on a new activity and listens for Post on
// the main thread's looper.
func (u *UI) create(activity uintptr) {
	t := u.stubTable()
	var p [8]byte
	u.Load(p[:], activity) // ANativeActivity.callbacks is the first member
	callbacks := uintptr(binary.LittleEndian.Uint64(p[:]))
	for kind := cbStart; kind <= cbLowMemory; kind++ {
		binary.LittleEndian.PutUint64(p[:], uint64(t[kind]))
		u.Store(callbacks+uintptr(8*callbackSlot[kind]), p[:])
	}
	const looperEventInput = 1
	u.Call("libandroid.so", "ALooper_addFd", u.looper(), uintptr(wakePipe[0]), pollCallback(), looperEventInput, t[cbWake], 0)
	// Run anything posted before the looper was listening.
	_, _ = syscall.Write(int(wakePipe[1]), []byte{0})
}

// input drains the input queue (android/input.h). Motion events are reported
// and marked handled; keys are left to the system, so Back keeps working.
func (u *UI) input(handle func(*UI, Event)) {
	const motion = 2
	out := u.buffer()
	for u.queue != 0 {
		if int32(u.Call("libandroid.so", "AInputQueue_getEvent", u.queue, out).R) < 0 {
			return
		}
		var p [8]byte
		u.Load(p[:], out)
		event := uintptr(binary.LittleEndian.Uint64(p[:]))
		if u.Call("libandroid.so", "AInputQueue_preDispatchEvent", u.queue, event).R != 0 {
			continue
		}
		handled := uintptr(0)
		if int32(u.Call("libandroid.so", "AInputEvent_getType", event).R) == motion {
			action := int(u.Call("libandroid.so", "AMotionEvent_getAction", event).R) & 0xff
			x := u.Call("libandroid.so", "AMotionEvent_getX", event, 0).Float32()
			y := u.Call("libandroid.so", "AMotionEvent_getY", event, 0).Float32()
			if !math.IsNaN(float64(x)) && !math.IsNaN(float64(y)) {
				handle(u, Event{Kind: Touch, Action: action, X: x, Y: y})
				handled = 1
			}
		}
		u.Call("libandroid.so", "AInputQueue_finishEvent", u.queue, event, handled)
	}
}

// Sym returns the address of a function or object in a system library such as
// "libandroid.so". It panics if there is none: the names are fixed by the
// program, not by input.
func (u *UI) Sym(lib, name string) uintptr {
	key := lib + "\x00" + name
	if a := u.syms[key]; a != 0 {
		return a
	}
	h := u.libs[lib]
	if h == 0 {
		const rtldNow = 2
		h = u.port.Call(cimp_dlopen, []uintptr{u.symbolName(lib), rtldNow}, nil).R
		if h == 0 {
			panic("android: cannot open " + lib)
		}
		u.libs[lib] = h
	}
	a := u.port.Call(cimp_dlsym, []uintptr{h, u.symbolName(name)}, nil).R
	if a == 0 {
		panic("android: " + lib + " has no symbol " + name)
	}
	u.syms[key] = a
	return a
}

// Call calls a C function of a system library on the main thread with up to
// eight integer or pointer arguments. The function must not be variadic.
func (u *UI) Call(lib, name string, args ...uintptr) mobile.Value {
	return u.port.Call(u.Sym(lib, name), args, nil)
}

// buffer is a block of C memory that lasts as long as the process.
func (u *UI) buffer() uintptr {
	if u.scratch == 0 {
		// malloc is looked up by hand: CString needs this buffer.
		const rtldDefault = 0 // dlfcn.h, LP64
		malloc := u.port.Call(cimp_dlsym, []uintptr{rtldDefault, mallocName()}, nil).R
		if malloc == 0 {
			panic("android: no malloc")
		}
		u.scratch = u.port.Call(malloc, []uintptr{2 * scratchSize}, nil).R
		if u.scratch == 0 {
			panic("android: out of memory")
		}
	}
	return u.scratch
}

// mallocName is the address of the NUL-terminated string "malloc" in the
// library's read-only data: the one C string needed before there is any C
// memory to build strings in.
func mallocName() uintptr

// symbolName puts a name Sym looks up, cut at 4095 bytes, in C memory as a
// NUL-terminated string. Names have their own space, so that looking a function
// up never disturbs the call's arguments in the scratch buffer.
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

// Log writes a line to the system log at info priority.
func (u *UI) Log(tag, msg string) {
	const info = 4 // ANDROID_LOG_INFO
	// Resolve first: resolving uses the same buffer as the strings.
	write := u.Sym("liblog.so", "__android_log_write")
	b := u.buffer()
	line := append(append(append([]byte(tag), 0), msg...), 0)
	if len(line) > scratchSize {
		line = append(line[:scratchSize-1], 0)
	}
	storeMem(b, line)
	u.port.Call(write, []uintptr{info, b, b + uintptr(len(tag)+1)}, nil)
}
