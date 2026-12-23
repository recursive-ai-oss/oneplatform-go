//go:build darwin && !ios

#include "textflag.h"

// The invoke functions of a capture block, laid out as type blockLiteral: they
// keep the two arguments in the block (a at 32, b at 40), retaining those that
// are objects, then publish them by setting done (48). A store on x86-64 is a
// release store. They run on whatever thread the framework completes on and
// touch nothing of Go's. BX, preserved by the callee, holds the block.

// captureObjects(block, object, object)
TEXT captureObjects<>(SB),NOSPLIT|NOFRAME,$0
	PUSHQ BP
	MOVQ SP, BP
	PUSHQ BX
	PUSHQ BX // keeps SP 16-byte aligned at the calls
	MOVQ DI, BX
	MOVQ SI, 32(BX)
	MOVQ DX, 40(BX)
	MOVQ SI, DI
	CALL opdl_retain(SB)
	MOVQ 40(BX), DI
	CALL opdl_retain(SB)
	MOVQ $1, 48(BX)
	POPQ BX
	POPQ BX
	POPQ BP
	RET

// captureFlag(block, BOOL, object)
TEXT captureFlag<>(SB),NOSPLIT|NOFRAME,$0
	PUSHQ BP
	MOVQ SP, BP
	PUSHQ BX
	PUSHQ BX
	MOVQ DI, BX
	ANDQ $0xff, SI
	MOVQ SI, 32(BX)
	MOVQ DX, 40(BX)
	MOVQ DX, DI
	CALL opdl_retain(SB)
	MOVQ $1, 48(BX)
	POPQ BX
	POPQ BX
	POPQ BP
	RET

// captureError(block, object)
TEXT captureError<>(SB),NOSPLIT|NOFRAME,$0
	PUSHQ BP
	MOVQ SP, BP
	PUSHQ BX
	PUSHQ BX
	MOVQ DI, BX
	MOVQ SI, 32(BX)
	MOVQ $0, 40(BX)
	MOVQ SI, DI
	CALL opdl_retain(SB)
	MOVQ $1, 48(BX)
	POPQ BX
	POPQ BX
	POPQ BP
	RET

TEXT ·captureErrorAddr(SB),NOSPLIT,$0-8
	LEAQ captureError<>(SB), AX
	MOVQ AX, ret+0(FP)
	RET
TEXT ·captureObjectsAddr(SB),NOSPLIT,$0-8
	LEAQ captureObjects<>(SB), AX
	MOVQ AX, ret+0(FP)
	RET
TEXT ·captureFlagAddr(SB),NOSPLIT,$0-8
	LEAQ captureFlag<>(SB), AX
	MOVQ AX, ret+0(FP)
	RET
