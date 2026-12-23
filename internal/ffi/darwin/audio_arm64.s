//go:build darwin && !ios

#include "textflag.h"

// The output function of an audio queue, f(userData, queue, buffer): it marks
// the buffer as handed back by setting its mUserData (offset 24) to 1 with
// release order. It runs on the queue's thread and touches nothing of Go's.
TEXT queueDone<>(SB),NOSPLIT|NOFRAME,$0
	ADD $24, R2, R3
	MOVD $1, R4
	STLR R4, (R3)
	RET

TEXT ·queueDoneAddr(SB),NOSPLIT,$0-8
	MOVD $queueDone<>(SB), R0
	MOVD R0, ret+0(FP)
	RET
