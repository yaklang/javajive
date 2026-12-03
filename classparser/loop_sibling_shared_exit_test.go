package javaclassparser

import (
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/classfilebuilder"
)

// Two sibling arms of one outer loop each either continue it or run a private
// inner loop that exits to the same shared return. The exit of the outer loop
// only becomes provable once BOTH inner loops are structured, so the outer
// loop must still receive a break on the normal fall-through of each arm.
// Without one the outer `do { ... } while (true)` never terminates and the
// trailing return is pruned as unreachable: a program that still compiles and
// verifies but computes something else (CFG dominance, JLS 14.21).
func TestSiblingInnerLoopsSharingOuterLoopExitKeepBreaks(t *testing.T) {
	c := classfilebuilder.NewClass("loops/Sibling", "java/lang/Object", classfilebuilder.ACC_PUBLIC|classfilebuilder.ACC_SUPER)
	code := c.AddMethod(classfilebuilder.ACC_PUBLIC|classfilebuilder.ACC_STATIC, "run", "(II)I").Code()
	out, elseArm, done := code.NewLabel(), code.NewLabel(), code.NewLabel()
	inner1, inner2 := code.NewLabel(), code.NewLabel()
	// locals: 0=a 1=b 2=i 3=j 4=acc
	code.Emit(classfilebuilder.ICONST_0).Store(classfilebuilder.IntLocal, 2).
		Emit(classfilebuilder.ICONST_0).Store(classfilebuilder.IntLocal, 3).
		Emit(classfilebuilder.ICONST_0).Store(classfilebuilder.IntLocal, 4)
	code.Mark(out).
		Load(classfilebuilder.IntLocal, 2).Load(classfilebuilder.IntLocal, 3).Branch(classfilebuilder.IF_ICMPGE, elseArm).
		IInc(4, 1).IInc(2, 1).
		Load(classfilebuilder.IntLocal, 2).Load(classfilebuilder.IntLocal, 0).Branch(classfilebuilder.IF_ICMPNE, out)
	code.Mark(inner1).
		Load(classfilebuilder.IntLocal, 3).Load(classfilebuilder.IntLocal, 1).Branch(classfilebuilder.IF_ICMPGE, done).
		IInc(4, 10).IInc(3, 1).Branch(classfilebuilder.GOTO, inner1)
	code.Mark(elseArm).
		IInc(4, 2).IInc(3, 1).
		Load(classfilebuilder.IntLocal, 3).Load(classfilebuilder.IntLocal, 1).Branch(classfilebuilder.IF_ICMPNE, out)
	code.Mark(inner2).
		Load(classfilebuilder.IntLocal, 2).Load(classfilebuilder.IntLocal, 0).Branch(classfilebuilder.IF_ICMPGE, done).
		IInc(4, 100).IInc(2, 1).Branch(classfilebuilder.GOTO, inner2)
	code.Mark(done).Load(classfilebuilder.IntLocal, 4).Emit(classfilebuilder.IRETURN)
	raw, err := c.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	res, err := DecompileWithOptions(raw, DecompileOptions{Mode: Precision})
	if err != nil {
		t.Fatalf("decompile: %v", err)
	}
	if len(res.StubMethods) != 0 || strings.Contains(res.Source, DecompileStubMarker) {
		t.Fatalf("method must decompile without a stub:\n%s", res.Source)
	}
	if n := strings.Count(res.Source, "break;"); n != 2 {
		t.Fatalf("each arm must leave the outer loop with a break, got %d:\n%s", n, res.Source)
	}
	if !strings.Contains(res.Source, "return ") {
		t.Fatalf("shared return after the outer loop was dropped:\n%s", res.Source)
	}
}
