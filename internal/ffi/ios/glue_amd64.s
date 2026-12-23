//go:build ios

#include "go_asm.h"
#include "textflag.h"

DATA mallocStr<>+0(SB)/8, $"malloc\x00\x00"
GLOBL mallocStr<>(SB), RODATA|NOPTR, $8

// The callbacks. UIKit, libdispatch and the program's one call to mainLoopAddr
// enter them by the C calling convention with up to four arguments in DI, SI,
// DX, CX; the kind travels in AX.
#define STUB(name, kind) \
TEXT name(SB),NOSPLIT|NOFRAME,$0; \
	MOVQ $kind, AX; \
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
send:
	MOVLQZX ·eventPipe+4(SB), DI
	LEAQ MSG(SP), SI
	MOVQ $const_messageSize, DX
	CALL ios_write(SB)
	CMPQ AX, $const_messageSize
	JNE broken
	XORQ BX, BX // bytes of the command read so far
read:
	MOVLQZX ·cmdPipe(SB), DI
	LEAQ CMD(SP), SI
	ADDQ BX, SI
	MOVQ $const_commandSize, DX
	SUBQ BX, DX
	CALL ios_read(SB)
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

// func stubs(dst *[numCallbacks]uintptr)
TEXT ·stubs(SB),NOSPLIT,$0-8
	MOVQ dst+0(FP), AX
#define PUT(name, kind) \
	LEAQ name(SB), CX; \
	MOVQ CX, (kind*8)(AX)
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
	LEAQ onStart<>(SB), AX
	MOVQ AX, ret+0(FP)
	RET

TEXT dlsymThunk<>(SB),NOSPLIT|NOFRAME,$0
	JMP ios_dlsym(SB)

// func dlsymAddr() uintptr
TEXT ·dlsymAddr(SB),NOSPLIT,$0-8
	LEAQ dlsymThunk<>(SB), AX
	MOVQ AX, ret+0(FP)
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
