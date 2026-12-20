package javaclassparser

import (
	"encoding/binary"
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/classfilebuilder"
	"github.com/yaklang/javajive/classparser/decompiler/core"
)

func TestLongtailIfElseChainFlatteningAndInductiveElseIf(t *testing.T) {
	// 1. Deep early-return ladder (120 chained if/return/else branches):
	//    must flatten to depth-1 sibling `if` statements rather than 120 nested
	//    `}else{\n\tif (` blocks so recursive-descent parsers stay O(1) stack.
	const branches = 120
	cb := classfilebuilder.NewClass("example/DeepLadder", "java/lang/Object", 0x0021)
	m := cb.AddMethod(0x0009, "dispatch", "(I)I")
	c := m.Code()
	for i := 0; i < branches; i++ {
		next := c.NewLabel()
		c.Load(classfilebuilder.IntLocal, 0).
			Short(classfilebuilder.SIPUSH, i).
			Branch(classfilebuilder.IF_ICMPNE, next).
			Short(classfilebuilder.SIPUSH, i+1000).
			Emit(classfilebuilder.IRETURN).
			Mark(next)
	}
	c.Emit(classfilebuilder.ICONST_M1).Emit(classfilebuilder.IRETURN)
	raw, err := cb.Bytes()
	if err != nil {
		t.Fatalf("Bytes deep ladder: %v", err)
	}

	cf, err := Parse(raw)
	if err != nil {
		t.Fatalf("Parse deep ladder: %v", err)
	}
	src, err := NewClassObjectDumper(cf).DumpClass()
	if err != nil {
		t.Fatalf("DumpClass deep ladder: %v", err)
	}
	depth, maxDepth := 0, 0
	for _, ch := range src {
		switch ch {
		case '{':
			depth++
			if depth > maxDepth {
				maxDepth = depth
			}
		case '}':
			depth--
		}
	}
	if maxDepth > 6 {
		t.Fatalf("expected flattened deep early-return ladder with max brace depth <= 6, got %d", maxDepth)
	}
	if strings.Contains(src, "}else{\n\t\t\t\t\tif (") {
		t.Fatalf("unexpected deeply nested else-if staircase in output")
	}

	// 2. Inductive soundness check: when the leading arm falls through (assigns
	//    a local instead of returning), subsequent returning arms must remain
	//    attached via `else if` rather than becoming a detached sibling `if`
	//    that would execute after the leading arm!
	//    int f(int x) { int r = 0; if (x == 1) { r = 10; } else if (x == 2) { return 20; } else if (x == 3) { return 30; } else { r = 40; } return r; }
	cb2 := classfilebuilder.NewClass("example/FallThroughChain", "java/lang/Object", 0x0021)
	m2 := cb2.AddMethod(0x0009, "classify", "(I)I")
	c2 := m2.Code()
	l2 := c2.NewLabel()
	l3 := c2.NewLabel()
	l4 := c2.NewLabel()
	lend := c2.NewLabel()
	c2.Emit(classfilebuilder.ICONST_0).
		Store(classfilebuilder.IntLocal, 1).
		Load(classfilebuilder.IntLocal, 0).
		Emit(classfilebuilder.ICONST_1).
		Branch(classfilebuilder.IF_ICMPNE, l2).
		Byte(classfilebuilder.BIPUSH, 10).
		Store(classfilebuilder.IntLocal, 1).
		Branch(classfilebuilder.GOTO, lend).
		Mark(l2).
		Load(classfilebuilder.IntLocal, 0).
		Emit(classfilebuilder.ICONST_2).
		Branch(classfilebuilder.IF_ICMPNE, l3).
		Byte(classfilebuilder.BIPUSH, 20).
		Emit(classfilebuilder.IRETURN).
		Mark(l3).
		Load(classfilebuilder.IntLocal, 0).
		Emit(classfilebuilder.ICONST_3).
		Branch(classfilebuilder.IF_ICMPNE, l4).
		Byte(classfilebuilder.BIPUSH, 30).
		Emit(classfilebuilder.IRETURN).
		Mark(l4).
		Byte(classfilebuilder.BIPUSH, 40).
		Store(classfilebuilder.IntLocal, 1).
		Mark(lend).
		Load(classfilebuilder.IntLocal, 1).
		Emit(classfilebuilder.IRETURN)
	raw2, err := cb2.Bytes()
	if err != nil {
		t.Fatalf("Bytes fallthrough chain: %v", err)
	}
	cf2, err := Parse(raw2)
	if err != nil {
		t.Fatalf("Parse fallthrough chain: %v", err)
	}
	src2, err := NewClassObjectDumper(cf2).DumpClass()
	if err != nil {
		t.Fatalf("DumpClass fallthrough chain: %v", err)
	}
	if !strings.Contains(src2, "} else if (") {
		t.Fatalf("expected attached `else if` after fall-through arm, got:\n%s", src2)
	}
	if strings.Count(src2, "} else if (") < 2 {
		t.Fatalf("expected both returning arms after fall-through arm to remain attached via `else if`, got:\n%s", src2)
	}
}

func TestLongtailLambdaSummaryCacheBoundariesAndParsedClassKey(t *testing.T) {
	// Valid branch + tableswitch bytecode -> valid & branchTargetsValid.
	// 0: iload_0
	// 1: ifeq +5 (-> 6)
	// 4: iconst_1
	// 5: ireturn
	// 6: iconst_0
	// 7: ireturn
	validCode := []byte{
		core.OP_ILOAD_0,
		core.OP_IFEQ, 0, 5,
		core.OP_ICONST_1,
		core.OP_IRETURN,
		core.OP_ICONST_0,
		core.OP_IRETURN,
	}
	s1 := summarizeLambdaMethodOpcodesCached(validCode)
	if !s1.valid || !s1.branchTargetsValid {
		t.Fatalf("expected valid summary with valid branch targets, got valid=%v branchTargetsValid=%v", s1.valid, s1.branchTargetsValid)
	}
	if !s1.hasBoundary(0) || !s1.hasBoundary(1) || s1.hasBoundary(2) || !s1.hasBoundary(6) {
		t.Fatalf("unexpected boundary bitset on validCode")
	}
	// Cache hit must return the same pointer for identical bytecode.
	if s2 := summarizeLambdaMethodOpcodesCached(validCode); s2 != s1 {
		t.Fatalf("expected 4-way cache hit on identical bytecode")
	}

	// Mid-instruction branch target (1 + 1 = 2, inside ifeq operand) must fail branchTargetsValid.
	badBranch := append([]byte(nil), validCode...)
	badBranch[3] = 1
	sBad := summarizeLambdaMethodOpcodesCached(badBranch)
	if !sBad.valid || sBad.branchTargetsValid {
		t.Fatalf("expected valid=true branchTargetsValid=false for mid-instruction branch target, got valid=%v branchTargetsValid=%v", sBad.valid, sBad.branchTargetsValid)
	}

	// tableswitch at pc=0: pad=3, default=+20(->20), low=0, high=0, case0=+20(->20), pc=20: return.
	tsCode := make([]byte, 21)
	tsCode[0] = core.OP_TABLESWITCH
	binary.BigEndian.PutUint32(tsCode[4:8], 20)
	binary.BigEndian.PutUint32(tsCode[8:12], 0)
	binary.BigEndian.PutUint32(tsCode[12:16], 0)
	binary.BigEndian.PutUint32(tsCode[16:20], 20)
	tsCode[20] = core.OP_RETURN
	sTS := summarizeLambdaMethodOpcodesCached(tsCode)
	if !sTS.valid || !sTS.branchTargetsValid || sTS.switchCaseWork != 1 {
		t.Fatalf("tableswitch summary mismatch: valid=%v branchTargetsValid=%v switchCaseWork=%d", sTS.valid, sTS.branchTargetsValid, sTS.switchCaseWork)
	}

	// Bad tableswitch target (pc=19 is inside operand) must be rejected.
	badTS := append([]byte(nil), tsCode...)
	binary.BigEndian.PutUint32(badTS[16:20], 19)
	sBadTS := summarizeLambdaMethodOpcodesCached(badTS)
	if !sBadTS.valid || sBadTS.branchTargetsValid {
		t.Fatalf("expected invalid branch target for bad tableswitch, got valid=%v branchTargetsValid=%v", sBadTS.valid, sBadTS.branchTargetsValid)
	}

	// makeParsedClassKey determinism & distinctness.
	k1 := makeParsedClassKey(validCode)
	k2 := makeParsedClassKey(append([]byte(nil), validCode...))
	k3 := makeParsedClassKey(badBranch)
	if k1 != k2 {
		t.Fatalf("makeParsedClassKey not deterministic: %+v != %+v", k1, k2)
	}
	if k1 == k3 {
		t.Fatalf("makeParsedClassKey collided on distinct inputs: %+v", k1)
	}
}
