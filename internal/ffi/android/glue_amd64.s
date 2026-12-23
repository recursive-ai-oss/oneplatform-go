//go:build android

#include "go_asm.h"
#include "textflag.h"

// System calls of the x86-64 Linux ABI. The assembly uses them directly so that
// the main thread needs nothing from the C library to talk to Go.
#define SYS_read 0
#define SYS_write 1
#define SYS_rt_sigaction 13
#define SYS_rt_sigprocmask 14
#define SYS_getpid 39
#define SYS_gettid 186
#define SYS_pipe2 293
#define O_NONBLOCK 0x800
#define O_CLOEXEC 0x80000

DATA argv0<>+0(SB)/8, $"app\x00\x00\x00\x00\x00"
GLOBL argv0<>(SB), RODATA|NOPTR, $8
DATA mallocStr<>+0(SB)/8, $"malloc\x00\x00"
GLOBL mallocStr<>(SB), RODATA|NOPTR, $8

// The callbacks. Each is called by the C library's rules on a thread Go does
// not own; its arguments stay in DI, SI, DX, CX and its kind travels in AX.
#define STUB(name, kind) \
TEXT name(SB),NOSPLIT|NOFRAME,$0; \
	MOVQ $kind, AX; \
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

// Frame below the six saved registers: 0 outgoing stack arguments; 16 message
// (64); 80 command (144). Its size leaves SP 16-byte aligned for calls.
#define FRAME 232
#define MSG 16
#define CMD 80

// callback reports a callback to Go, then makes the calls Go asks for until it
// is told to return.
TEXT callback<>(SB),NOSPLIT|NOFRAME,$0
	PUSHQ BP
	PUSHQ BX
	PUSHQ R12
	PUSHQ R13
	PUSHQ R14
	PUSHQ R15
	SUBQ $FRAME, SP
	MOVQ AX, (MSG+0)(SP)
	MOVQ DI, (MSG+8)(SP)
	MOVQ SI, (MSG+16)(SP)
	MOVQ DX, (MSG+24)(SP)
	MOVQ CX, (MSG+32)(SP)
	MOVQ $0, (MSG+40)(SP)
	MOVQ $0, (MSG+48)(SP)
	MOVQ $0, (MSG+56)(SP)
	TESTQ AX, AX
	JNE send
	CMPL ·started(SB), $0
	JNE send
	CALL startRuntime<>(SB)
send:
	MOVLQZX ·eventPipe+4(SB), DI
	LEAQ MSG(SP), SI
	MOVQ $const_messageSize, DX
	MOVQ $SYS_write, AX
	SYSCALL
	CMPQ AX, $-4 // EINTR
	JEQ send
	CMPQ AX, $const_messageSize
	JNE broken
next:
	XORQ BX, BX // bytes of the command read so far
read:
	MOVLQZX ·cmdPipe(SB), DI
	LEAQ CMD(SP), SI
	ADDQ BX, SI
	MOVQ $const_commandSize, DX
	SUBQ BX, DX
	MOVQ $SYS_read, AX
	SYSCALL
	CMPQ AX, $-4
	JEQ read
	CMPQ AX, $0
	JLE broken
	ADDQ AX, BX
	CMPQ BX, $const_commandSize
	JLT read
	CMPQ (CMD+0)(SP), $0
	JNE call
	MOVQ (CMD+8)(SP), AX
	ADDQ $FRAME, SP
	POPQ R15
	POPQ R14
	POPQ R13
	POPQ R12
	POPQ BX
	POPQ BP
	RET
call:
	MOVQ (CMD+64)(SP), AX // seventh and eighth arguments go on the stack
	MOVQ AX, 0(SP)
	MOVQ (CMD+72)(SP), AX
	MOVQ AX, 8(SP)
	MOVSD (CMD+80)(SP), X0
	MOVSD (CMD+88)(SP), X1
	MOVSD (CMD+96)(SP), X2
	MOVSD (CMD+104)(SP), X3
	MOVSD (CMD+112)(SP), X4
	MOVSD (CMD+120)(SP), X5
	MOVSD (CMD+128)(SP), X6
	MOVSD (CMD+136)(SP), X7
	MOVQ (CMD+16)(SP), DI
	MOVQ (CMD+24)(SP), SI
	MOVQ (CMD+32)(SP), DX
	MOVQ (CMD+40)(SP), CX
	MOVQ (CMD+48)(SP), R8
	MOVQ (CMD+56)(SP), R9
	MOVQ (CMD+8)(SP), R11
	CALL R11
	MOVQ $-1, (MSG+0)(SP) // a result
	MOVQ AX, (MSG+8)(SP)
	MOVSD X0, (MSG+16)(SP)
	MOVSD X1, (MSG+24)(SP)
	JMP send
broken:
	INT $3
	JMP broken

// startRuntime runs once, on the main thread: it makes the pipes, remembers the
// platform's signal dispositions and starts the thread the Go runtime lives on.
// That thread inherits a mask that blocks every signal; the runtime unblocks
// the ones it needs on its own threads.
TEXT startRuntime<>(SB),NOSPLIT|NOFRAME,$0
	SUBQ $40, SP // 0 pthread_t; 8 new mask; 16 old mask
	MOVQ $·eventPipe(SB), DI
	MOVQ $O_CLOEXEC, SI
	MOVQ $SYS_pipe2, AX
	SYSCALL
	TESTQ AX, AX
	JNE broken
	MOVQ $·cmdPipe(SB), DI
	MOVQ $O_CLOEXEC, SI
	MOVQ $SYS_pipe2, AX
	SYSCALL
	TESTQ AX, AX
	JNE broken
	MOVQ $·wakePipe(SB), DI
	MOVQ $(O_CLOEXEC|O_NONBLOCK), SI
	MOVQ $SYS_pipe2, AX
	SYSCALL
	TESTQ AX, AX
	JNE broken
	MOVQ $1, R12
save:
	MOVQ R12, DI
	MOVQ $0, SI
	MOVQ R12, DX
	SHLQ $5, DX
	LEAQ ·oldActions(SB), AX
	ADDQ AX, DX
	MOVQ $8, R10
	MOVQ $SYS_rt_sigaction, AX
	SYSCALL
	INCQ R12
	CMPQ R12, $64
	JLE save
	MOVQ $-1, 8(SP)
	MOVQ $0, DI // SIG_BLOCK
	LEAQ 8(SP), SI
	LEAQ 16(SP), DX
	MOVQ $8, R10
	MOVQ $SYS_rt_sigprocmask, AX
	SYSCALL
	MOVL $1, ·started(SB)
	LEAQ 0(SP), DI
	MOVQ $0, SI
	LEAQ goThread<>(SB), DX
	MOVQ $0, CX
	MOVQ ·cimp_pthread_create(SB), AX
	CALL AX
	TESTL AX, AX
	JNE broken
	MOVQ $2, DI // SIG_SETMASK
	LEAQ 16(SP), SI
	MOVQ $0, DX
	MOVQ $8, R10
	MOVQ $SYS_rt_sigprocmask, AX
	SYSCALL
	ADDQ $40, SP
	RET
broken:
	INT $3
	JMP broken

// goThread is the process start of a Go program on a thread of our own: it lays
// out argc, argv, the environment and an empty auxiliary vector (the runtime
// then reads /proc/self/auxv) and enters the runtime, which never returns.
TEXT goThread<>(SB),NOSPLIT|NOFRAME,$0
	LEAQ argv0<>(SB), AX
	MOVQ AX, ·argBlock+0(SB)
	MOVQ $0, ·argBlock+8(SB)
	LEAQ ·argBlock+16(SB), DI // next slot
	MOVQ ·cimp_environ(SB), BX
	MOVQ (BX), BX
	XORQ CX, CX
env:
	CMPQ CX, $900
	JGE end
	MOVQ (BX)(CX*8), AX
	TESTQ AX, AX
	JEQ end
	MOVQ AX, (DI)
	ADDQ $8, DI
	INCQ CX
	JMP env
end:
	MOVQ $0, 0(DI) // end of the environment
	MOVQ $0, 8(DI) // AT_NULL
	MOVQ $0, 16(DI)
	MOVQ $1, DI
	LEAQ ·argBlock(SB), SI
	JMP runtime·rt0_go(SB)

// signal stands in front of the runtime's handler for the signals it needs.
// Faults in Go code and the runtime's preemption signal go to the runtime;
// everything else goes to the handler the platform had installed. So does
// anything on the main thread, which is never the runtime's, even while it runs
// the assembly above.
// DI = signal, SI = siginfo, DX = ucontext.
#define UC_SP 160
#define UC_PC 168
TEXT signal<>(SB),NOSPLIT|NOFRAME,$0
	MOVQ $SYS_gettid, AX
	SYSCALL
	MOVQ AX, R8
	MOVQ $SYS_getpid, AX
	SYSCALL
	CMPQ AX, R8
	JEQ forward
	CMPL DI, $23 // SIGURG
	JNE fault
	CMPL 8(SI), $-6 // si_code SI_TKILL: the runtime signals its own threads
	JEQ togo
	JMP forward
fault:
	MOVQ UC_PC(DX), AX
	TESTQ AX, AX
	JNE inside
	MOVQ UC_SP(DX), AX // a call of a nil function
	MOVQ (AX), AX
inside:
	LEAQ runtime·text(SB), CX
	CMPQ AX, CX
	JCS forward
	LEAQ runtime·etext(SB), CX
	CMPQ AX, CX
	JCC forward
togo:
	LEAQ ·goHandlers(SB), AX
	MOVLQZX DI, CX
	JMP (AX)(CX*8)
forward:
	LEAQ ·oldActions(SB), AX
	MOVLQZX DI, CX
	SHLQ $5, CX
	ADDQ CX, AX
	CMPQ (AX), $1 // SIG_IGN
	JEQ done
	CMPQ (AX), $0
	JEQ fallback
	JMP (AX)
fallback:
	CMPL DI, $23
	JEQ done
	// The default action: restore it and let the fault happen again.
	MOVQ AX, SI
	MOVQ $0, DX
	MOVQ $8, R10
	MOVQ $SYS_rt_sigaction, AX
	SYSCALL
done:
	RET

// func installSignals()
//
// For every signal whose disposition the runtime changed: put signal in front
// of the runtime's handler if it needs the signal, ignore SIGQUIT if it had no
// handler (the Java runtime waits for it with sigwait), and otherwise give the
// signal back to the platform.
TEXT ·installSignals(SB),NOSPLIT,$40-0
	MOVQ $1, R12
loop:
	CMPQ R12, $9 // SIGKILL
	JEQ next
	CMPQ R12, $19 // SIGSTOP
	JEQ next
	MOVQ R12, DI
	MOVQ $0, SI
	LEAQ 0(SP), DX // the current action: handler, flags, restorer, mask
	MOVQ $8, R10
	MOVQ $SYS_rt_sigaction, AX
	SYSCALL
	TESTQ AX, AX
	JNE next
	MOVQ R12, R13
	SHLQ $5, R13
	LEAQ ·oldActions(SB), AX
	ADDQ AX, R13
	MOVQ 0(SP), BX
	CMPQ BX, (R13)
	JEQ next
	CMPQ R12, $4 // SIGILL
	JEQ wrap
	CMPQ R12, $5 // SIGTRAP
	JEQ wrap
	CMPQ R12, $7 // SIGBUS
	JEQ wrap
	CMPQ R12, $8 // SIGFPE
	JEQ wrap
	CMPQ R12, $11 // SIGSEGV
	JEQ wrap
	CMPQ R12, $23 // SIGURG
	JEQ wrap
	CMPQ R12, $3 // SIGQUIT
	JNE restore
	CMPQ (R13), $0
	JNE restore
	MOVQ $1, 0(SP) // SIG_IGN
	JMP set
wrap:
	LEAQ ·goHandlers(SB), AX
	MOVQ BX, (AX)(R12*8)
	LEAQ signal<>(SB), AX
	MOVQ AX, 0(SP)
set:
	LEAQ 0(SP), SI
	JMP apply
restore:
	MOVQ R13, SI
apply:
	MOVQ R12, DI
	MOVQ $0, DX
	MOVQ $8, R10
	MOVQ $SYS_rt_sigaction, AX
	SYSCALL
next:
	INCQ R12
	CMPQ R12, $64
	JLE loop
	RET

// func stubs(dst *[numCallbacks]uintptr)
TEXT ·stubs(SB),NOSPLIT,$0-8
	MOVQ dst+0(FP), AX
#define PUT(name, kind) \
	LEAQ name(SB), CX; \
	MOVQ CX, (kind*8)(AX)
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
	LEAQ mallocStr<>(SB), AX
	MOVQ AX, ret+0(FP)
	RET

// func loadMem(dst []byte, src uintptr)
TEXT ·loadMem(SB),NOSPLIT,$24-32
	MOVQ dst_base+0(FP), AX
	MOVQ src+24(FP), BX
	MOVQ dst_len+8(FP), CX
	MOVQ AX, 0(SP)
	MOVQ BX, 8(SP)
	MOVQ CX, 16(SP)
	CALL runtime·memmove(SB)
	RET

// func storeMem(dst uintptr, src []byte)
TEXT ·storeMem(SB),NOSPLIT,$24-32
	MOVQ dst+0(FP), AX
	MOVQ src_base+8(FP), BX
	MOVQ src_len+16(FP), CX
	MOVQ AX, 0(SP)
	MOVQ BX, 8(SP)
	MOVQ CX, 16(SP)
	CALL runtime·memmove(SB)
	RET
