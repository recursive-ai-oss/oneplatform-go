//go:build darwin && !ios

#include "go_asm.h"
#include "textflag.h"

// Register use follows the System V Application Binary Interface for x86-64:
// DI, SI, DX, CX, R8, R9 and X0-X7 pass arguments, AX (with DX) and X0 (with
// X1) return results, and BX, BP, SP and R12-R15 are preserved by the callee.
// The Go g register lives in thread-local storage, which C leaves alone.
//
// SP is moved through a scratch register, so the assembler does not count the
// change as an unbalanced frame.

// SAVEHOST stores the Go side's callee-saved registers in the frame at DI.
#define SAVEHOST \
	MOVQ SP, (frame_host+0)(DI); \
	MOVQ BX, (frame_host+8)(DI); \
	MOVQ R12, (frame_host+24)(DI); \
	MOVQ R13, (frame_host+32)(DI); \
	MOVQ R14, (frame_host+40)(DI); \
	MOVQ R15, (frame_host+48)(DI)

// LOADHOST restores them from the frame at DI.
#define LOADHOST \
	MOVQ (frame_host+0)(DI), SP; \
	MOVQ (frame_host+8)(DI), BX; \
	MOVQ (frame_host+16)(DI), BP; \
	MOVQ (frame_host+24)(DI), R12; \
	MOVQ (frame_host+32)(DI), R13; \
	MOVQ (frame_host+40)(DI), R14; \
	MOVQ (frame_host+48)(DI), R15

#define COPYSTACK(off) \
	MOVQ (frame_stack+off)(R12), AX; \
	MOVQ AX, off(SP)

// enter(frame *frame): called on the system stack with DI = frame. Runs
// frame.fn on the C stack at frame.sp. R12 holds the frame across the call:
// the callee preserves it, also when a callback suspends and later resumes it.
TEXT enter<>(SB),NOSPLIT|NOFRAME,$0
	MOVQ BP, (frame_host+16)(DI) // outside the macro, where vet sees it
	SAVEHOST
	MOVQ DI, ·current(SB)
	MOVQ DI, R12
	// The eight stack words start at SP, which is 16-byte aligned at the call.
	MOVQ frame_sp(R12), AX
	SUBQ $64, AX
	ANDQ $~15, AX
	MOVQ AX, SP
	COPYSTACK(0)
	COPYSTACK(8)
	COPYSTACK(16)
	COPYSTACK(24)
	COPYSTACK(32)
	COPYSTACK(40)
	COPYSTACK(48)
	COPYSTACK(56)
	MOVSD (frame_flts+0)(R12), X0
	MOVSD (frame_flts+8)(R12), X1
	MOVSD (frame_flts+16)(R12), X2
	MOVSD (frame_flts+24)(R12), X3
	MOVSD (frame_flts+32)(R12), X4
	MOVSD (frame_flts+40)(R12), X5
	MOVSD (frame_flts+48)(R12), X6
	MOVSD (frame_flts+56)(R12), X7
	MOVQ frame_fn(R12), R11
	MOVQ (frame_ints+0)(R12), DI
	MOVQ (frame_ints+8)(R12), SI
	MOVQ (frame_ints+16)(R12), DX
	MOVQ (frame_ints+24)(R12), CX
	MOVQ (frame_ints+32)(R12), R8
	MOVQ (frame_ints+40)(R12), R9
	MOVL $8, AX // vector registers used, for a variadic callee
	XORL BP, BP
	CALL R11
	MOVQ AX, frame_r0(R12)
	MOVQ DX, frame_r1(R12)
	MOVSD X0, (frame_f+0)(R12)
	MOVSD X1, (frame_f+8)(R12)
	MOVQ $0, frame_status(R12)
	MOVQ R12, DI
	LOADHOST
	XORL AX, AX
	RET

// plain(frame *frame): calls frame.fn on the current (system) stack.
TEXT plain<>(SB),NOSPLIT|NOFRAME,$0
	PUSHQ BP
	MOVQ SP, BP
	PUSHQ BX
	PUSHQ BX // keeps SP 16-byte aligned at the call
	MOVQ DI, BX
	MOVQ SP, R11
	SUBQ $64, R11
	MOVQ R11, SP
	MOVQ (frame_stack+0)(BX), AX
	MOVQ AX, 0(SP)
	MOVQ (frame_stack+8)(BX), AX
	MOVQ AX, 8(SP)
	MOVQ (frame_stack+16)(BX), AX
	MOVQ AX, 16(SP)
	MOVQ (frame_stack+24)(BX), AX
	MOVQ AX, 24(SP)
	MOVQ (frame_stack+32)(BX), AX
	MOVQ AX, 32(SP)
	MOVQ (frame_stack+40)(BX), AX
	MOVQ AX, 40(SP)
	MOVQ (frame_stack+48)(BX), AX
	MOVQ AX, 48(SP)
	MOVQ (frame_stack+56)(BX), AX
	MOVQ AX, 56(SP)
	MOVSD (frame_flts+0)(BX), X0
	MOVSD (frame_flts+8)(BX), X1
	MOVSD (frame_flts+16)(BX), X2
	MOVSD (frame_flts+24)(BX), X3
	MOVSD (frame_flts+32)(BX), X4
	MOVSD (frame_flts+40)(BX), X5
	MOVSD (frame_flts+48)(BX), X6
	MOVSD (frame_flts+56)(BX), X7
	MOVQ frame_fn(BX), R11
	MOVQ (frame_ints+0)(BX), DI
	MOVQ (frame_ints+8)(BX), SI
	MOVQ (frame_ints+16)(BX), DX
	MOVQ (frame_ints+24)(BX), CX
	MOVQ (frame_ints+32)(BX), R8
	MOVQ (frame_ints+40)(BX), R9
	MOVL $8, AX // vector registers used, for a variadic callee
	CALL R11
	MOVQ AX, frame_r0(BX)
	MOVQ DX, frame_r1(BX)
	MOVSD X0, (frame_f+0)(BX)
	MOVSD X1, (frame_f+8)(BX)
	MOVQ SP, R11
	ADDQ $64, R11
	MOVQ R11, SP
	POPQ BX
	POPQ BX
	POPQ BP
	XORL AX, AX
	RET

// The save area a callback builds below its return address, lowest address
// first: DI, SI, DX, CX, R8, R9, X0-X7, BX, BP, R12-R15 and the stret flag
// (read by Go as type saved).
#define SAVESIZE 168
#define STRET 160

// callback is the implementation of every method we add to a class;
// callbackStret of those returning a structure through a pointer.
TEXT callback<>(SB),NOSPLIT|NOFRAME,$0
	XORL R10, R10
	JMP common<>(SB)

TEXT callbackStret<>(SB),NOSPLIT|NOFRAME,$0
	MOVL $1, R10
	JMP common<>(SB)

TEXT common<>(SB),NOSPLIT|NOFRAME,$0
	MOVQ SP, R11
	SUBQ $SAVESIZE, R11
	MOVQ R11, SP
	MOVQ DI, 0(SP)
	MOVQ SI, 8(SP)
	MOVQ DX, 16(SP)
	MOVQ CX, 24(SP)
	MOVQ R8, 32(SP)
	MOVQ R9, 40(SP)
	MOVSD X0, 48(SP)
	MOVSD X1, 56(SP)
	MOVSD X2, 64(SP)
	MOVSD X3, 72(SP)
	MOVSD X4, 80(SP)
	MOVSD X5, 88(SP)
	MOVSD X6, 96(SP)
	MOVSD X7, 104(SP)
	MOVQ BX, 112(SP)
	MOVQ BP, 120(SP)
	MOVQ R12, 128(SP)
	MOVQ R13, 136(SP)
	MOVQ R14, 144(SP)
	MOVQ R15, 152(SP)
	MOVQ R10, STRET(SP)
	// Only a call made on the C stack can be served.
	MOVQ SP, R11
	CMPQ R11, ·stackLo(SB)
	JCS refuse
	CMPQ R11, ·stackHi(SB)
	JCC refuse
	MOVQ ·current(SB), DI
	TESTQ DI, DI
	JZ refuse
	MOVQ R11, frame_save(DI)
	MOVQ $1, frame_status(DI)
	LOADHOST
	XORL AX, AX
	RET
refuse:
	// No register that the caller relies on has been changed.
	MOVQ 0(SP), DI
	XORL AX, AX
	XORL DX, DX
	TESTQ R10, R10
	JZ done
	MOVQ $0, 0(DI)
	MOVQ $0, 8(DI)
	MOVQ $0, 16(DI)
	MOVQ $0, 24(DI)
	MOVQ DI, AX
done:
	XORPS X0, X0
	XORPS X1, X1
	MOVQ SP, R11
	ADDQ $SAVESIZE, R11
	MOVQ R11, SP
	RET

// resume(frame *frame): returns from the suspended callback with the values
// Go left in its save area.
TEXT resume<>(SB),NOSPLIT|NOFRAME,$0
	MOVQ BP, (frame_host+16)(DI) // outside the macro, where vet sees it
	SAVEHOST
	MOVQ DI, ·current(SB)
	MOVQ frame_save(DI), R11
	MOVQ R11, SP
	MOVQ 112(SP), BX
	MOVQ 120(SP), BP
	MOVQ 128(SP), R12
	MOVQ 136(SP), R13
	MOVQ 144(SP), R14
	MOVQ 152(SP), R15
	MOVSD 48(SP), X0
	MOVSD 56(SP), X1
	MOVQ 0(SP), AX
	MOVQ 8(SP), DX
	MOVQ SP, R11
	ADDQ $SAVESIZE, R11
	MOVQ R11, SP
	RET

TEXT dlopenThunk<>(SB),NOSPLIT|NOFRAME,$0
	JMP opdl_dlopen(SB)
TEXT dlsymThunk<>(SB),NOSPLIT|NOFRAME,$0
	JMP opdl_dlsym(SB)
TEXT mainThreadThunk<>(SB),NOSPLIT|NOFRAME,$0
	JMP opdl_pthread_main_np(SB)

TEXT ·enterAddr(SB),NOSPLIT,$0-8
	LEAQ enter<>(SB), AX
	MOVQ AX, ret+0(FP)
	RET

TEXT ·resumeAddr(SB),NOSPLIT,$0-8
	LEAQ resume<>(SB), AX
	MOVQ AX, ret+0(FP)
	RET

TEXT ·plainAddr(SB),NOSPLIT,$0-8
	LEAQ plain<>(SB), AX
	MOVQ AX, ret+0(FP)
	RET

TEXT ·callbackAddr(SB),NOSPLIT,$0-8
	LEAQ callback<>(SB), AX
	MOVQ AX, ret+0(FP)
	RET

TEXT ·callbackStretAddr(SB),NOSPLIT,$0-8
	LEAQ callbackStret<>(SB), AX
	MOVQ AX, ret+0(FP)
	RET

TEXT ·dlopenAddr(SB),NOSPLIT,$0-8
	LEAQ dlopenThunk<>(SB), AX
	MOVQ AX, ret+0(FP)
	RET

TEXT ·dlsymAddr(SB),NOSPLIT,$0-8
	LEAQ dlsymThunk<>(SB), AX
	MOVQ AX, ret+0(FP)
	RET

TEXT ·mainThreadAddr(SB),NOSPLIT,$0-8
	LEAQ mainThreadThunk<>(SB), AX
	MOVQ AX, ret+0(FP)
	RET
