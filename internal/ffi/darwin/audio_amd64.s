//go:build darwin && !ios

#include "textflag.h"

// The output function of an audio queue, f(userData, queue, buffer): it marks
// the buffer as handed back by setting its mUserData (offset 24) to 1. A store
// on x86-64 is a release store. It runs on the queue's thread and touches
// nothing of Go's.
TEXT queueDone<>(SB),NOSPLIT|NOFRAME,$0
	MOVQ $1, 24(DX)
	RET

TEXT ·queueDoneAddr(SB),NOSPLIT,$0-8
	LEAQ queueDone<>(SB), AX
	MOVQ AX, ret+0(FP)
	RET
