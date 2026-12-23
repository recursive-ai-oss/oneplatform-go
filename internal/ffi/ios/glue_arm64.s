//go:build ios

#include "go_asm.h"
#include "textflag.h"

DATA mallocStr<>+0(SB)/8, $"malloc\x00\x00"
GLOBL mallocStr<>(SB), RODATA|NOPTR, $8

// The callbacks. UIKit, libdispatch and the program's one call to mainLoopAddr
// enter them by the C calling convention with up to four arguments in R0-R3;
// the kind travels in R16.
#define STUB(name, kind) \
TEXT name(SB),NOSPLIT|NOFRAME,$0; \
	MOVD $kind, R16; \
	JMP callback<>(SB)

STUB(onStart<>, const_cbStart)
STUB(onLaunched<>, const_cbLaunched)
STUB(onConnect<>, const_cbConnect)
STUB(onBackground<>, const_cbBackground)
STUB(onForeground<>, const_cbForeground)
STUB(onActive<>, const_cbActive)
STUB(onResign<>, const_cbResign)
STUB(onTouchBegan<>, const_cbTouchBegan)
STUB(onPosted<>, const_cbPosted)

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
send:
	MOVWU ·eventPipe+4(SB), R0
	ADD $MSG, RSP, R1
	MOVD $const_messageSize, R2
	BL ios_write(SB)
	CMP $const_messageSize, R0
	BNE broken
	MOVD $0, R19 // bytes of the command read so far
read:
	MOVWU ·cmdPipe(SB), R0
	ADD $CMD, RSP, R1
	ADD R19, R1
	MOVD $const_commandSize, R2
	SUB R19, R2
	BL ios_read(SB)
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

// func stubs(dst *[numCallbacks]uintptr)
TEXT ·stubs(SB),NOSPLIT,$0-8
	MOVD dst+0(FP), R0
#define PUT(name, kind) \
	MOVD $name(SB), R1; \
	MOVD R1, (kind*8)(R0)
	PUT(onStart<>, const_cbStart)
	PUT(onLaunched<>, const_cbLaunched)
	PUT(onConnect<>, const_cbConnect)
	PUT(onBackground<>, const_cbBackground)
	PUT(onForeground<>, const_cbForeground)
	PUT(onActive<>, const_cbActive)
	PUT(onResign<>, const_cbResign)
	PUT(onTouchBegan<>, const_cbTouchBegan)
	PUT(onPosted<>, const_cbPosted)
	RET

// func mainLoopAddr() uintptr
TEXT ·mainLoopAddr(SB),NOSPLIT,$0-8
	MOVD $onStart<>(SB), R0
	MOVD R0, ret+0(FP)
	RET

TEXT dlsymThunk<>(SB),NOSPLIT|NOFRAME,$0
	JMP ios_dlsym(SB)

// func dlsymAddr() uintptr
TEXT ·dlsymAddr(SB),NOSPLIT,$0-8
	MOVD $dlsymThunk<>(SB), R0
	MOVD R0, ret+0(FP)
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
