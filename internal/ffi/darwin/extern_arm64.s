//go:build darwin && !ios && arm64

#include "go_asm.h"
#include "textflag.h"

// plainf(frame *frame): like plain, with the floating-point argument and
// result registers. Used off the main thread, where no callback can be served.
TEXT plainf<>(SB),NOSPLIT|NOFRAME,$0
	STP.W (R29, R30), -32(RSP)
	MOVD RSP, R29
	MOVD R19, 16(RSP)
	MOVD R0, R19
	MOVD R0, R9
	MOVD frame_fn(R9), R16
	FMOVD (frame_flts+0)(R9), F0
	FMOVD (frame_flts+8)(R9), F1
	FMOVD (frame_flts+16)(R9), F2
	FMOVD (frame_flts+24)(R9), F3
	FMOVD (frame_flts+32)(R9), F4
	FMOVD (frame_flts+40)(R9), F5
	FMOVD (frame_flts+48)(R9), F6
	FMOVD (frame_flts+56)(R9), F7
	LDP (frame_ints+0)(R9), (R0, R1)
	LDP (frame_ints+16)(R9), (R2, R3)
	LDP (frame_ints+32)(R9), (R4, R5)
	LDP (frame_ints+48)(R9), (R6, R7)
	BL (R16)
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

// The invoke functions of a capture block, laid out as type captureBlock:
// they keep the two arguments in the block, retaining those that are objects,
// then publish them by setting done with release order. They run on whatever
// thread the framework completes on and touch nothing of Go's.

// captureObjects(block, object, object)
TEXT captureObjects<>(SB),NOSPLIT|NOFRAME,$0
	STP.W (R29, R30), -32(RSP)
	MOVD RSP, R29
	MOVD R19, 16(RSP)
	MOVD R0, R19
	MOVD R1, 32(R19)
	MOVD R2, 40(R19)
	MOVD R1, R0
	BL opdl_retain(SB)
	MOVD 40(R19), R0
	BL opdl_retain(SB)
	ADD $48, R19, R3
	MOVD $1, R4
	STLR R4, (R3)
	MOVD 16(RSP), R19
	LDP.P 32(RSP), (R29, R30)
	RET

// captureFlag(block, BOOL, object)
TEXT captureFlag<>(SB),NOSPLIT|NOFRAME,$0
	STP.W (R29, R30), -32(RSP)
	MOVD RSP, R29
	MOVD R19, 16(RSP)
	MOVD R0, R19
	AND $0xff, R1, R1
	MOVD R1, 32(R19)
	MOVD R2, 40(R19)
	MOVD R2, R0
	BL opdl_retain(SB)
	ADD $48, R19, R3
	MOVD $1, R4
	STLR R4, (R3)
	MOVD 16(RSP), R19
	LDP.P 32(RSP), (R29, R30)
	RET

TEXT ·plainfAddr(SB),NOSPLIT,$0-8
	MOVD $plainf<>(SB), R0
	MOVD R0, ret+0(FP)
	RET
TEXT ·captureObjectsAddr(SB),NOSPLIT,$0-8
	MOVD $captureObjects<>(SB), R0
	MOVD R0, ret+0(FP)
	RET
TEXT ·captureFlagAddr(SB),NOSPLIT,$0-8
	MOVD $captureFlag<>(SB), R0
	MOVD R0, ret+0(FP)
	RET
