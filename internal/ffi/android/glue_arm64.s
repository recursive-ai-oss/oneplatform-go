//go:build android

#include "go_asm.h"
#include "textflag.h"

// System calls of the arm64 Linux ABI. The assembly uses them directly so that
// the main thread needs nothing from the C library to talk to Go.
#define SYS_read 63
#define SYS_write 64
#define SYS_pipe2 59
#define SYS_rt_sigaction 134
#define SYS_rt_sigprocmask 135
#define SYS_getpid 172
#define SYS_gettid 178
#define O_NONBLOCK 0x800
#define O_CLOEXEC 0x80000

DATA argv0<>+0(SB)/8, $"app\x00\x00\x00\x00\x00"
GLOBL argv0<>(SB), RODATA|NOPTR, $8
DATA mallocStr<>+0(SB)/8, $"malloc\x00\x00"
GLOBL mallocStr<>(SB), RODATA|NOPTR, $8

// The callbacks. Each is called by the C library's rules on a thread Go does
// not own; its arguments stay in R0-R3 and its kind travels in R16.
#define STUB(name, kind) \
TEXT name(SB),NOSPLIT|NOFRAME,$0; \
	MOVD $kind, R16; \
	JMP callback<>(SB)

// The library exports this as ANativeActivity_onCreate.
STUB(·cexp_ANativeActivity_onCreate, const_cbCreate)
STUB(onStart<>, const_cbStart)
STUB(onResume<>, const_cbResume)
STUB(onPause<>, const_cbPause)
STUB(onStop<>, const_cbStop)
STUB(onDestroy<>, const_cbDestroy)
STUB(onFocus<>, const_cbFocus)
STUB(onWindowCreated<>, const_cbWindowCreated)
STUB(onWindowResized<>, const_cbWindowResized)
STUB(onRedraw<>, const_cbRedraw)
STUB(onWindowDestroyed<>, const_cbWindowDestroyed)
STUB(onInputCreated<>, const_cbInputCreated)
STUB(onInputDestroyed<>, const_cbInputDestroyed)
STUB(onConfigChanged<>, const_cbConfigChanged)
STUB(onLowMemory<>, const_cbLowMemory)
STUB(onInput<>, const_cbInput)
STUB(onWake<>, const_cbWake)

// Frame: 0 R29,R30; 16 R19-R27,g; 96 F8-F15; 160 message (64); 224 command (144).
#define FRAME 384
#define MSG 160
#define CMD 224

// callback reports a callback to Go, then makes the calls Go asks for until it
// is told to return.
TEXT callback<>(SB),NOSPLIT|NOFRAME,$0
	SUB $FRAME, RSP
	STP (R29, R30), 0(RSP)
	STP (R19, R20), 16(RSP)
	STP (R21, R22), 32(RSP)
	STP (R23, R24), 48(RSP)
	STP (R25, R26), 64(RSP)
	STP (R27, g), 80(RSP)
	FSTPD (F8, F9), 96(RSP)
	FSTPD (F10, F11), 112(RSP)
	FSTPD (F12, F13), 128(RSP)
	FSTPD (F14, F15), 144(RSP)
	MOVD R16, (MSG+0)(RSP)
	MOVD R0, (MSG+8)(RSP)
	MOVD R1, (MSG+16)(RSP)
	MOVD R2, (MSG+24)(RSP)
	MOVD R3, (MSG+32)(RSP)
	MOVD ZR, (MSG+40)(RSP)
	MOVD ZR, (MSG+48)(RSP)
	MOVD ZR, (MSG+56)(RSP)
	CBNZ R16, send
	MOVWU ·started(SB), R4
	CBNZ R4, send
	BL startRuntime<>(SB)
send:
	MOVWU ·eventPipe+4(SB), R0
	ADD $MSG, RSP, R1
	MOVD $const_messageSize, R2
	MOVD $SYS_write, R8
	SVC
	CMP $-4, R0 // EINTR
	BEQ send
	CMP $const_messageSize, R0
	BNE broken
next:
	MOVD $0, R19 // bytes of the command read so far
read:
	MOVWU ·cmdPipe(SB), R0
	ADD $CMD, RSP, R1
	ADD R19, R1
	MOVD $const_commandSize, R2
	SUB R19, R2
	MOVD $SYS_read, R8
	SVC
	CMP $-4, R0
	BEQ read
	CMP $0, R0
	BLE broken
	ADD R0, R19
	CMP $const_commandSize, R19
	BLT read
	MOVD (CMD+0)(RSP), R4
	CBNZ R4, call
	MOVD (CMD+8)(RSP), R0
	FLDPD 96(RSP), (F8, F9)
	FLDPD 112(RSP), (F10, F11)
	FLDPD 128(RSP), (F12, F13)
	FLDPD 144(RSP), (F14, F15)
	LDP 16(RSP), (R19, R20)
	LDP 32(RSP), (R21, R22)
	LDP 48(RSP), (R23, R24)
	LDP 64(RSP), (R25, R26)
	LDP 80(RSP), (R27, g)
	LDP 0(RSP), (R29, R30)
	ADD $FRAME, RSP
	RET
call:
	FMOVD (CMD+80)(RSP), F0
	FMOVD (CMD+88)(RSP), F1
	FMOVD (CMD+96)(RSP), F2
	FMOVD (CMD+104)(RSP), F3
	FMOVD (CMD+112)(RSP), F4
	FMOVD (CMD+120)(RSP), F5
	FMOVD (CMD+128)(RSP), F6
	FMOVD (CMD+136)(RSP), F7
	MOVD (CMD+8)(RSP), R16
	MOVD (CMD+16)(RSP), R0
	MOVD (CMD+24)(RSP), R1
	MOVD (CMD+32)(RSP), R2
	MOVD (CMD+40)(RSP), R3
	MOVD (CMD+48)(RSP), R4
	MOVD (CMD+56)(RSP), R5
	MOVD (CMD+64)(RSP), R6
	MOVD (CMD+72)(RSP), R7
	BL (R16)
	MOVD $-1, R4 // a result
	MOVD R4, (MSG+0)(RSP)
	MOVD R0, (MSG+8)(RSP)
	FMOVD F0, (MSG+16)(RSP)
	FMOVD F1, (MSG+24)(RSP)
	B send
broken:
	BRK

// startRuntime runs once, on the main thread: it makes the pipes, remembers the
// platform's signal dispositions and starts the thread the Go runtime lives on.
// That thread inherits a mask that blocks every signal; the runtime unblocks
// the ones it needs on its own threads.
TEXT startRuntime<>(SB),NOSPLIT|NOFRAME,$0
	SUB $64, RSP // 0 R29,R30; 16 pthread_t; 24 new mask; 32 old mask; 40 R19
	STP (R29, R30), 0(RSP)
	MOVD R19, 40(RSP)
	MOVD $·eventPipe(SB), R0
	MOVD $O_CLOEXEC, R1
	MOVD $SYS_pipe2, R8
	SVC
	CBNZ R0, broken
	MOVD $·cmdPipe(SB), R0
	MOVD $O_CLOEXEC, R1
	MOVD $SYS_pipe2, R8
	SVC
	CBNZ R0, broken
	MOVD $·wakePipe(SB), R0
	MOVD $(O_CLOEXEC|O_NONBLOCK), R1
	MOVD $SYS_pipe2, R8
	SVC
	CBNZ R0, broken
	MOVD $1, R19
save:
	MOVD R19, R0
	MOVD $0, R1
	MOVD $·oldActions(SB), R2
	ADD R19<<5, R2
	MOVD $8, R3
	MOVD $SYS_rt_sigaction, R8
	SVC
	ADD $1, R19
	CMP $64, R19
	BLE save
	MOVD $-1, R4
	MOVD R4, 24(RSP)
	MOVD $0, R0 // SIG_BLOCK
	ADD $24, RSP, R1
	ADD $32, RSP, R2
	MOVD $8, R3
	MOVD $SYS_rt_sigprocmask, R8
	SVC
	MOVD $1, R4
	MOVW R4, ·started(SB)
	ADD $16, RSP, R0
	MOVD $0, R1
	MOVD $goThread<>(SB), R2
	MOVD $0, R3
	MOVD ·cimp_pthread_create(SB), R16
	BL (R16)
	CBNZ R0, broken
	MOVD $2, R0 // SIG_SETMASK
	ADD $32, RSP, R1
	MOVD $0, R2
	MOVD $8, R3
	MOVD $SYS_rt_sigprocmask, R8
	SVC
	MOVD 40(RSP), R19
	LDP 0(RSP), (R29, R30)
	ADD $64, RSP
	RET
broken:
	BRK

// goThread is the process start of a Go program on a thread of our own: it lays
// out argc, argv, the environment and an empty auxiliary vector (the runtime
// then reads /proc/self/auxv) and enters the runtime, which never returns.
TEXT goThread<>(SB),NOSPLIT|NOFRAME,$0
	MOVD $·argBlock(SB), R3
	MOVD $argv0<>(SB), R4
	MOVD R4, 0(R3)
	MOVD ZR, 8(R3)
	ADD $16, R3, R5 // next slot
	MOVD ·cimp_environ(SB), R6
	MOVD (R6), R6
	MOVD $0, R7
env:
	CMP $900, R7
	BGE end
	MOVD (R6)(R7<<3), R4
	CBZ R4, end
	MOVD R4, (R5)
	ADD $8, R5
	ADD $1, R7
	B env
end:
	MOVD ZR, 0(R5) // end of the environment
	MOVD ZR, 8(R5) // AT_NULL
	MOVD ZR, 16(R5)
	MOVD $1, R0
	MOVD $·argBlock(SB), R1
	JMP runtime·rt0_go(SB)

// signal stands in front of the runtime's handler for the signals it needs.
// Faults in Go code and the runtime's preemption signal go to the runtime;
// everything else goes to the handler the platform had installed. So does
// anything on the main thread, which is never the runtime's, even while it runs
// the assembly above.
// R0 = signal, R1 = siginfo, R2 = ucontext.
#define UC_PC 440
#define UC_LR 424
TEXT signal<>(SB),NOSPLIT|NOFRAME,$0
	MOVD R0, R6 // system calls return in R0
	MOVD $SYS_gettid, R8
	SVC
	MOVD R0, R7
	MOVD $SYS_getpid, R8
	SVC
	CMP R0, R7
	MOVD R6, R0
	BEQ forward
	MOVD $·goHandlers(SB), R3
	MOVD (R3)(R0<<3), R3
	CMP $23, R0 // SIGURG
	BNE fault
	MOVW 8(R1), R4 // si_code
	CMNW $6, R4    // SI_TKILL: the runtime signals its own threads
	BEQ togo
	B forward
fault:
	MOVD UC_PC(R2), R4
	CBNZ R4, inside
	MOVD UC_LR(R2), R4 // a call of a nil function
inside:
	MOVD $runtime·text(SB), R5
	CMP R5, R4
	BLO forward
	MOVD $runtime·etext(SB), R5
	CMP R5, R4
	BHS forward
togo:
	JMP (R3)
forward:
	MOVD $·oldActions(SB), R3
	ADD R0<<5, R3
	MOVD (R3), R4
	CMP $1, R4 // SIG_IGN
	BEQ done
	CBZ R4, fallback
	JMP (R4)
fallback:
	CMP $23, R0
	BEQ done
	// The default action: restore it and let the fault happen again.
	MOVD R3, R1
	MOVD $0, R2
	MOVD $8, R3
	MOVD $SYS_rt_sigaction, R8
	SVC
done:
	RET

// func installSignals()
//
// For every signal whose disposition the runtime changed: put signal in front
// of the runtime's handler if it needs the signal, ignore SIGQUIT if it had no
// handler (the Java runtime waits for it with sigwait), and otherwise give the
// signal back to the platform.
TEXT ·installSignals(SB),NOSPLIT,$48-0
	MOVD $1, R19
loop:
	CMP $9, R19 // SIGKILL
	BEQ next
	CMP $19, R19 // SIGSTOP
	BEQ next
	MOVD R19, R0
	MOVD $0, R1
	ADD $8, RSP, R2 // the current action: handler, flags, restorer, mask
	MOVD $8, R3
	MOVD $SYS_rt_sigaction, R8
	SVC
	CBNZ R0, next
	MOVD $·oldActions(SB), R20
	ADD R19<<5, R20
	MOVD 8(RSP), R4
	MOVD (R20), R5
	CMP R4, R5
	BEQ next
	CMP $4, R19 // SIGILL
	BEQ wrap
	CMP $5, R19 // SIGTRAP
	BEQ wrap
	CMP $7, R19 // SIGBUS
	BEQ wrap
	CMP $8, R19 // SIGFPE
	BEQ wrap
	CMP $11, R19 // SIGSEGV
	BEQ wrap
	CMP $23, R19 // SIGURG
	BEQ wrap
	CMP $3, R19 // SIGQUIT
	BNE restore
	CBNZ R5, restore
	MOVD $1, R5
	MOVD R5, 8(RSP) // SIG_IGN
	B set
wrap:
	MOVD $·goHandlers(SB), R6
	MOVD R4, (R6)(R19<<3)
	MOVD $signal<>(SB), R4
	MOVD R4, 8(RSP)
set:
	ADD $8, RSP, R1
	B apply
restore:
	MOVD R20, R1
apply:
	MOVD R19, R0
	MOVD $0, R2
	MOVD $8, R3
	MOVD $SYS_rt_sigaction, R8
	SVC
next:
	ADD $1, R19
	CMP $64, R19
	BLE loop
	RET

// func stubs(dst *[numCallbacks]uintptr)
TEXT ·stubs(SB),NOSPLIT,$0-8
	MOVD dst+0(FP), R0
#define PUT(name, kind) \
	MOVD $name(SB), R1; \
	MOVD R1, (kind*8)(R0)
	PUT(·cexp_ANativeActivity_onCreate, const_cbCreate)
	PUT(onStart<>, const_cbStart)
	PUT(onResume<>, const_cbResume)
	PUT(onPause<>, const_cbPause)
	PUT(onStop<>, const_cbStop)
	PUT(onDestroy<>, const_cbDestroy)
	PUT(onFocus<>, const_cbFocus)
	PUT(onWindowCreated<>, const_cbWindowCreated)
	PUT(onWindowResized<>, const_cbWindowResized)
	PUT(onRedraw<>, const_cbRedraw)
	PUT(onWindowDestroyed<>, const_cbWindowDestroyed)
	PUT(onInputCreated<>, const_cbInputCreated)
	PUT(onInputDestroyed<>, const_cbInputDestroyed)
	PUT(onConfigChanged<>, const_cbConfigChanged)
	PUT(onLowMemory<>, const_cbLowMemory)
	PUT(onInput<>, const_cbInput)
	PUT(onWake<>, const_cbWake)
	RET

// func mallocName() uintptr
TEXT ·mallocName(SB),NOSPLIT,$0-8
	MOVD $mallocStr<>(SB), R0
	MOVD R0, ret+0(FP)
	RET

// func loadMem(dst []byte, src uintptr)
TEXT ·loadMem(SB),NOSPLIT,$32-32
	MOVD dst_base+0(FP), R0
	MOVD src+24(FP), R1
	MOVD dst_len+8(FP), R2
	MOVD R0, 8(RSP)
	MOVD R1, 16(RSP)
	MOVD R2, 24(RSP)
	CALL runtime·memmove(SB)
	RET

// func storeMem(dst uintptr, src []byte)
TEXT ·storeMem(SB),NOSPLIT,$32-32
	MOVD dst+0(FP), R0
	MOVD src_base+8(FP), R1
	MOVD src_len+16(FP), R2
	MOVD R0, 8(RSP)
	MOVD R1, 16(RSP)
	MOVD R2, 24(RSP)
	CALL runtime·memmove(SB)
	RET
