package core

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

// TestSplitCompilerDeconstructionHandlers verifies that disjoint single-accessor
// exception-table entries targeting javac's shared 8-instruction MatchException
// deconstruction handler are split into per-row clones preserving the original
// local slot (within CodeLimits.MaxLocals) and leaving the caller's slice
// unmutated, while non-canonical or reachable handlers remain untouched.
func TestSplitCompilerDeconstructionHandlers(t *testing.T) {
	cp := map[int]values.JavaValue{
		1: values.NewJavaClassValue(types.NewJavaClass("java.lang.Throwable")),
		2: values.NewJavaClassValue(types.NewJavaClass("java.lang.MatchException")),
		3: &values.JavaClassMember{Name: "java/lang/Throwable", Member: "toString", Description: "()Ljava/lang/String;"},
		4: &values.JavaClassMember{Name: "java/lang/MatchException", Member: "<init>", Description: "(Ljava/lang/String;Ljava/lang/Throwable;)V"},
		5: &values.JavaClassMember{Name: "pkg/Pair", Member: "first", Description: "()Ljava/lang/Object;"},
		6: &values.JavaClassMember{Name: "pkg/Pair", Member: "second", Description: "()Ljava/lang/Object;"},
	}
	cpGetter := func(i int) values.JavaValue { return cp[i] }

	// Build bytecode:
	//  0: aload_0
	//  1: invokevirtual #5 (first)   [protected row 0: 1..4]
	//  4: astore_1
	//  5: aload_0
	//  6: invokevirtual #6 (second)  [protected row 1: 6..9]
	//  9: astore_2
	// 10: return
	// 11: astore_3                   [shared MatchException handler at PC 11]
	// 12: new #2
	// 15: dup
	// 16: aload_3
	// 17: invokevirtual #3
	// 20: aload_3
	// 21: invokespecial #4
	// 24: athrow
	code := []byte{
		byte(OP_ALOAD_0),
		byte(OP_INVOKEVIRTUAL), 0, 5,
		byte(OP_ASTORE_1),
		byte(OP_ALOAD_0),
		byte(OP_INVOKEVIRTUAL), 0, 6,
		byte(OP_ASTORE_2),
		byte(OP_RETURN),
		byte(OP_ASTORE_3),
		byte(OP_NEW), 0, 2,
		byte(OP_DUP),
		byte(OP_ALOAD_3),
		byte(OP_INVOKEVIRTUAL), 0, 3,
		byte(OP_ALOAD_3),
		byte(OP_INVOKESPECIAL), 0, 4,
		byte(OP_ATHROW),
	}

	origRow0 := &ExceptionTableEntry{StartPc: 1, EndPc: 4, HandlerPc: 11, CatchType: 1}
	origRow1 := &ExceptionTableEntry{StartPc: 6, EndPc: 9, HandlerPc: 11, CatchType: 1}
	origTable := []*ExceptionTableEntry{origRow0, origRow1}

	d := NewDecompiler(code, cpGetter)
	d.CodeLimits = CodeLimits{Present: true, MaxLocals: 4, MaxStack: 4}
	d.ExceptionTable = origTable
	if err := d.ParseOpcode(); err != nil {
		t.Fatalf("ParseOpcode: %v", err)
	}
	origOpsLen := len(d.opCodes)
	d.splitCompilerDeconstructionHandlers()

	if !d.deconstructionHandlersSplit {
		t.Fatal("expected splitCompilerDeconstructionHandlers to split shared MatchException handler")
	}
	if origRow0.HandlerPc != 11 || origRow1.HandlerPc != 11 {
		t.Fatalf("caller ExceptionTable entries were mutated: row0=%d row1=%d", origRow0.HandlerPc, origRow1.HandlerPc)
	}
	if len(d.ExceptionTable) != 2 {
		t.Fatalf("expected 2 exception rows, got %d", len(d.ExceptionTable))
	}
	h0, h1 := d.ExceptionTable[0].HandlerPc, d.ExceptionTable[1].HandlerPc
	if h0 == 11 || h1 == 11 || h0 == h1 {
		t.Fatalf("expected distinct cloned HandlerPcs != 11, got h0=%d h1=%d", h0, h1)
	}
	if len(d.opCodes) != origOpsLen+16 {
		t.Fatalf("expected 16 appended clone opcodes, got delta %d", len(d.opCodes)-origOpsLen)
	}
	// Every cloned handler must stay within declared MaxLocals=4 (reusing slot 3).
	for _, h := range []uint16{h0, h1} {
		idx, ok := d.offsetToOpcodeIndex[h]
		if !ok || idx+7 >= len(d.opCodes) {
			t.Fatalf("missing cloned handler at PC %d", h)
		}
		block := d.opCodes[idx : idx+8]
		if !d.isCompilerDeconstructionHandlerBlock(block) {
			t.Fatalf("cloned handler at PC %d failed canonical handler check", h)
		}
		if slot := GetStoreIdx(block[0]); slot != 3 || slot >= d.CodeLimits.MaxLocals {
			t.Fatalf("cloned handler slot=%d exceeds or differs from orig slot 3 (MaxLocals=%d)", slot, d.CodeLimits.MaxLocals)
		}
	}

	// Negative 1: single row targeting shared handler must not split.
	dSingle := NewDecompiler(code, cpGetter)
	dSingle.ExceptionTable = []*ExceptionTableEntry{{StartPc: 1, EndPc: 4, HandlerPc: 11, CatchType: 1}}
	if err := dSingle.ParseOpcode(); err != nil {
		t.Fatalf("ParseOpcode(single): %v", err)
	}
	dSingle.splitCompilerDeconstructionHandlers()
	if dSingle.deconstructionHandlersSplit || dSingle.ExceptionTable[0].HandlerPc != 11 {
		t.Fatal("single-row handler must not be split")
	}

	// Negative 2: handler reachable by fall-through (replace return with nop) must not split.
	fallCode := append([]byte(nil), code...)
	fallCode[10] = byte(OP_NOP)
	dFall := NewDecompiler(fallCode, cpGetter)
	dFall.ExceptionTable = []*ExceptionTableEntry{
		{StartPc: 1, EndPc: 4, HandlerPc: 11, CatchType: 1},
		{StartPc: 6, EndPc: 9, HandlerPc: 11, CatchType: 1},
	}
	if err := dFall.ParseOpcode(); err != nil {
		t.Fatalf("ParseOpcode(fallthrough): %v", err)
	}
	dFall.splitCompilerDeconstructionHandlers()
	if dFall.deconstructionHandlersSplit {
		t.Fatal("fall-through reachable handler must not be split")
	}

	// Negative 3: handler reachable by explicit branch must not split.
	branchCode := []byte{
		byte(OP_ALOAD_0),
		byte(OP_INVOKEVIRTUAL), 0, 5,
		byte(OP_ASTORE_1),
		byte(OP_ALOAD_0),
		byte(OP_INVOKEVIRTUAL), 0, 6,
		byte(OP_ASTORE_2),
		byte(OP_GOTO), 0, 3, // jumps directly to PC 13 (handler start)
		byte(OP_ASTORE_3),
		byte(OP_NEW), 0, 2,
		byte(OP_DUP),
		byte(OP_ALOAD_3),
		byte(OP_INVOKEVIRTUAL), 0, 3,
		byte(OP_ALOAD_3),
		byte(OP_INVOKESPECIAL), 0, 4,
		byte(OP_ATHROW),
	}
	dBranch := NewDecompiler(branchCode, cpGetter)
	dBranch.ExceptionTable = []*ExceptionTableEntry{
		{StartPc: 1, EndPc: 4, HandlerPc: 13, CatchType: 1},
		{StartPc: 6, EndPc: 9, HandlerPc: 13, CatchType: 1},
	}
	if err := dBranch.ParseOpcode(); err != nil {
		t.Fatalf("ParseOpcode(branch): %v", err)
	}
	dBranch.splitCompilerDeconstructionHandlers()
	if dBranch.deconstructionHandlersSplit {
		t.Fatal("branch-reachable handler must not be split")
	}
}
