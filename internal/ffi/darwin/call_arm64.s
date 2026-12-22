//go:build darwin && !ios && arm64

#include "go_asm.h"
#include "textflag.h"

// Register use follows the Procedure Call Standard for the Arm 64-bit
// Architecture: x0-x7 and d0-d7 pass arguments, x8 an indirect result, and
// x19-x29, sp and d8-d15 are preserved by the callee. Apple reserves x18.
// The Go g register is x28.

// SAVEHOST stores the Go side's callee-saved registers in the frame at R9.
#define SAVEHOST \
	STP (R19, R20), (frame_host+0)(R9); \
	STP (R21, R22), (frame_host+16)(R9); \
	STP (R23, R24), (frame_host+32)(R9); \
	STP (R25, R26), (frame_host+48)(R9); \
	MOVD R27, (frame_host+64)(R9); \
	MOVD g, (frame_host+72)(R9); \
	FSTPD (F8, F9), (frame_host+96)(R9); \
	FSTPD (F10, F11), (frame_host+112)(R9); \
	FSTPD (F12, F13), (frame_host+128)(R9); \
	FSTPD (F14, F15), (frame_host+144)(R9); \
	MOVD RSP, R10; \
	MOVD R10, (frame_host+160)(R9)

// LOADHOST restores them from the frame at R9.
#define LOADHOST \
	MOVD (frame_host+160)(R9), R10; \
	MOVD R10, RSP; \
	LDP (frame_host+0)(R9), (R19, R20); \
	LDP (frame_host+16)(R9), (R21, R22); \
	LDP (frame_host+32)(R9), (R23, R24); \
	LDP (frame_host+48)(R9), (R25, R26); \
	MOVD (frame_host+72)(R9), g; \
	LDP (frame_host+80)(R9), (R29, R30); \
	FLDPD (frame_host+96)(R9), (F8, F9); \
	FLDPD (frame_host+112)(R9), (F10, F11); \
	FLDPD (frame_host+128)(R9), (F12, F13); \
	FLDPD (frame_host+144)(R9), (F14, F15); \
	MOVD (frame_host+64)(R9), R27

#define LOADFLOATS \
	FMOVD (frame_flts+0)(R9), F0; \
	FMOVD (frame_flts+8)(R9), F1; \
	FMOVD (frame_flts+16)(R9), F2; \
	FMOVD (frame_flts+24)(R9), F3; \
	FMOVD (frame_flts+32)(R9), F4; \
	FMOVD (frame_flts+40)(R9), F5; \
	FMOVD (frame_flts+48)(R9), F6; \
	FMOVD (frame_flts+56)(R9), F7

#define LOADINTS \
	LDP (frame_ints+0)(R9), (R0, R1); \
	LDP (frame_ints+16)(R9), (R2, R3); \
	LDP (frame_ints+32)(R9), (R4, R5); \
	LDP (frame_ints+48)(R9), (R6, R7)

// enter(frame *frame): called on the system stack with R0 = frame. Runs
// frame.fn on the C stack at frame.sp. x19 holds the frame across the call:
// the callee preserves it, also when a callback suspends and later resumes it.
TEXT enter<>(SB),NOSPLIT|NOFRAME,$0
	MOVD R0, R9
	STP (R29, R30), (frame_host+80)(R9)
	SAVEHOST
	MOVD R9, ·current(SB)
	MOVD R9, R19
	MOVD frame_sp(R9), R10
	SUB $32, R10, R10
	MOVD R10, RSP
	LDP (frame_stack+0)(R9), (R11, R12)
	STP (R11, R12), 0(RSP)
	LDP (frame_stack+16)(R9), (R11, R12)
	STP (R11, R12), 16(RSP)
	LOADFLOATS
	MOVD frame_fn(R9), R16
	LOADINTS
	MOVD $0, R29
	BL (R16)
	MOVD R19, R9
	MOVD R0, frame_r0(R9)
	MOVD R1, frame_r1(R9)
	FSTPD (F0, F1), (frame_f+0)(R9)
	FSTPD (F2, F3), (frame_f+16)(R9)
	MOVD ZR, frame_status(R9)
	LOADHOST
	MOVD $0, R0
	RET

// plain(frame *frame): calls frame.fn on the current (system) stack.
TEXT plain<>(SB),NOSPLIT|NOFRAME,$0
	STP.W (R29, R30), -32(RSP)
	MOVD RSP, R29
	MOVD R19, 16(RSP)
	MOVD R0, R19
	MOVD R0, R9
	SUB $32, RSP
	LDP (frame_stack+0)(R9), (R11, R12)
	STP (R11, R12), 0(RSP)
	LDP (frame_stack+16)(R9), (R11, R12)
	STP (R11, R12), 16(RSP)
	LOADFLOATS
	MOVD frame_fn(R9), R16
	LOADINTS
	BL (R16)
	ADD $32, RSP
	MOVD R0, frame_r0(R19)
	MOVD R1, frame_r1(R19)
	FMOVD F0, (frame_f+0)(R19)
	FMOVD F1, (frame_f+8)(R19)
	FMOVD F2, (frame_f+16)(R19)
	FMOVD F3, (frame_f+24)(R19)
	MOVD 16(RSP), R19
	LDP.P 32(RSP), (R29, R30)
	MOVD $0, R0
	RET

// The save area a callback builds on the C stack, lowest address first:
// x0-x7, x8, d0-d7 (read by Go as type saved), then x19-x30 and d8-d15.
#define SAVESIZE 320

// callback is the implementation of every method we add to a class.
TEXT callback<>(SB),NOSPLIT|NOFRAME,$0
	SUB $SAVESIZE, RSP
	STP (R0, R1), 0(RSP)
	STP (R2, R3), 16(RSP)
	STP (R4, R5), 32(RSP)
	STP (R6, R7), 48(RSP)
	MOVD R8, 64(RSP)
	FSTPD (F0, F1), 72(RSP)
	FSTPD (F2, F3), 88(RSP)
	FSTPD (F4, F5), 104(RSP)
	FSTPD (F6, F7), 120(RSP)
	STP (R19, R20), 144(RSP)
	STP (R21, R22), 160(RSP)
	STP (R23, R24), 176(RSP)
	STP (R25, R26), 192(RSP)
	MOVD R27, 208(RSP)
	MOVD g, 216(RSP)
	STP (R29, R30), 224(RSP)
	FSTPD (F8, F9), 240(RSP)
	FSTPD (F10, F11), 256(RSP)
	FSTPD (F12, F13), 272(RSP)
	FSTPD (F14, F15), 288(RSP)
	// Only a call made on the C stack can be served.
	MOVD RSP, R10
	MOVD ·stackLo(SB), R11
	CMP R11, R10
	BLO refuse
	MOVD ·stackHi(SB), R11
	CMP R11, R10
	BHS refuse
	MOVD ·current(SB), R9
	CBZ R9, refuse
	MOVD R10, frame_save(R9)
	MOVD $1, R11
	MOVD R11, frame_status(R9)
	LOADHOST
	MOVD $0, R0
	RET
refuse:
	LDP 144(RSP), (R19, R20)
	LDP 160(RSP), (R21, R22)
	LDP 176(RSP), (R23, R24)
	LDP 192(RSP), (R25, R26)
	MOVD 216(RSP), g
	LDP 224(RSP), (R29, R30)
	MOVD 208(RSP), R27
	ADD $SAVESIZE, RSP
	MOVD $0, R0
	MOVD $0, R1
	FMOVD ZR, F0
	FMOVD ZR, F1
	FMOVD ZR, F2
	FMOVD ZR, F3
	RET

// resume(frame *frame): returns from the suspended callback with the values
// Go left in its save area.
TEXT resume<>(SB),NOSPLIT|NOFRAME,$0
	MOVD R0, R9
	STP (R29, R30), (frame_host+80)(R9)
	SAVEHOST
	MOVD R9, ·current(SB)
	MOVD frame_save(R9), R10
	MOVD R10, RSP
	LDP 144(RSP), (R19, R20)
	LDP 160(RSP), (R21, R22)
	LDP 176(RSP), (R23, R24)
	LDP 192(RSP), (R25, R26)
	MOVD 216(RSP), g
	LDP 224(RSP), (R29, R30)
	FLDPD 240(RSP), (F8, F9)
	FLDPD 256(RSP), (F10, F11)
	FLDPD 272(RSP), (F12, F13)
	FLDPD 288(RSP), (F14, F15)
	FLDPD 72(RSP), (F0, F1)
	FLDPD 88(RSP), (F2, F3)
	LDP 0(RSP), (R0, R1)
	MOVD 208(RSP), R27
	ADD $SAVESIZE, RSP
	RET

TEXT dlopenThunk<>(SB),NOSPLIT|NOFRAME,$0
	B opdl_dlopen(SB)
TEXT dlsymThunk<>(SB),NOSPLIT|NOFRAME,$0
	B opdl_dlsym(SB)
TEXT mainThreadThunk<>(SB),NOSPLIT|NOFRAME,$0
	B opdl_pthread_main_np(SB)

TEXT ·enterAddr(SB),NOSPLIT,$0-8
	MOVD $enter<>(SB), R0
	MOVD R0, ret+0(FP)
	RET
TEXT ·resumeAddr(SB),NOSPLIT,$0-8
	MOVD $resume<>(SB), R0
	MOVD R0, ret+0(FP)
	RET
TEXT ·plainAddr(SB),NOSPLIT,$0-8
	MOVD $plain<>(SB), R0
	MOVD R0, ret+0(FP)
	RET
TEXT ·callbackAddr(SB),NOSPLIT,$0-8
	MOVD $callback<>(SB), R0
	MOVD R0, ret+0(FP)
	RET
TEXT ·callbackStretAddr(SB),NOSPLIT,$0-8
	MOVD $callback<>(SB), R0
	MOVD R0, ret+0(FP)
	RET
TEXT ·dlopenAddr(SB),NOSPLIT,$0-8
	MOVD $dlopenThunk<>(SB), R0
	MOVD R0, ret+0(FP)
	RET
TEXT ·dlsymAddr(SB),NOSPLIT,$0-8
	MOVD $dlsymThunk<>(SB), R0
	MOVD R0, ret+0(FP)
	RET
TEXT ·mainThreadAddr(SB),NOSPLIT,$0-8
	MOVD $mainThreadThunk<>(SB), R0
	MOVD R0, ret+0(FP)
	RET
