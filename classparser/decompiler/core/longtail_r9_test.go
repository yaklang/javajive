package core

import (
	"slices"
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	"github.com/yaklang/javajive/internal/omap"
)

func TestPatternSwitchCheckcastAndBooleanReturn(t *testing.T) {
	fc := &class_context.ClassContext{
		PackageName: "example",
		ClassName:   "Host",
		IsStatic:    true,
	}

	d := &Decompiler{
		FunctionContext: fc,
		constantPoolGetter: func(idx int) values.JavaValue {
			switch idx {
			case 1:
				return values.NewJavaClassValue(types.NewJavaClass("example.SubNode"))
			case 2:
				return values.NewJavaClassValue(types.NewJavaClass("java.lang.Object"))
			default:
				return nil
			}
		},
	}

	// Non-Object CHECKCAST must emit an explicit cast so subtype methods compile.
	stack := []string{"u"}
	checkcastSub := &OpCode{Instr: &Instruction{OpCode: OP_CHECKCAST}, Data: []byte{0x00, 0x01}}
	if !simExprOp(d, checkcastSub, &stack, map[int]string{}) {
		t.Fatal("simExprOp(OP_CHECKCAST SubNode) returned false")
	}
	if len(stack) != 1 || stack[0] != "((SubNode)(u))" {
		t.Fatalf("OP_CHECKCAST SubNode stack = %v, want [((SubNode)(u))]", stack)
	}

	// Redundant CHECKCAST to java.lang.Object must remain a no-op.
	stackObj := []string{"u"}
	checkcastObj := &OpCode{Instr: &Instruction{OpCode: OP_CHECKCAST}, Data: []byte{0x00, 0x02}}
	if !simExprOp(d, checkcastObj, &stackObj, map[int]string{}) {
		t.Fatal("simExprOp(OP_CHECKCAST Object) returned false")
	}
	if len(stackObj) != 1 || stackObj[0] != "u" {
		t.Fatalf("OP_CHECKCAST Object stack = %v, want [u]", stackObj)
	}

	// Empty stack must fail closed.
	var empty []string
	if simExprOp(d, checkcastSub, &empty, map[int]string{}) {
		t.Fatal("simExprOp(OP_CHECKCAST) on empty stack should return false")
	}

	// Pattern switch expression returning boolean must narrow 0/1 arms to false/true.
	mt, err := types.ParseMethodDescriptor("(Ljava/lang/Object;)Z")
	if err != nil {
		t.Fatalf("ParseMethodDescriptor: %v", err)
	}
	d2 := &Decompiler{
		FunctionContext: fc,
		FunctionType:    mt.FunctionType(),
		constantPoolGetter: func(idx int) values.JavaValue {
			if idx == 20 {
				return values.NewJavaClassValue(types.NewJavaClass("java.lang.String"))
			}
			return nil
		},
	}

	mkOp := func(off uint16, code int, data ...byte) *OpCode {
		return &OpCode{CurrentOffset: off, Instr: &Instruction{OpCode: code}, Data: data}
	}
	u16 := func(v int) []byte { return []byte{byte(v >> 8), byte(v)} }
	i16 := func(v int) []byte { return []byte{byte(int16(v) >> 8), byte(int16(v))} }

	swCases := omap.NewEmptyOrderedMap[int, int32]()
	swCases.Set(0, 20)
	op0 := mkOp(0, OP_ALOAD_0)
	op1 := mkOp(1, OP_ASTORE_1)
	op2 := mkOp(2, OP_ICONST_0)
	op3 := mkOp(3, OP_ISTORE_2)
	op4 := mkOp(4, OP_ALOAD_1)
	op5 := mkOp(5, OP_ILOAD_2)
	op6 := mkOp(6, OP_INVOKEDYNAMIC, 0x00, 0x0a, 0x00, 0x00)
	op11 := &OpCode{CurrentOffset: 11, Instr: &Instruction{OpCode: OP_TABLESWITCH}, SwitchJmpCase: swCases, SwitchDefaultOffset: 27}
	op20 := mkOp(20, OP_ALOAD_1)
	op21 := mkOp(21, OP_CHECKCAST, u16(20)...)
	op24 := mkOp(24, OP_ASTORE_3)
	op25 := mkOp(25, OP_ICONST_1)
	op26 := mkOp(26, OP_GOTO, i16(2)...) // 26 + 2 = 28
	op27 := mkOp(27, OP_ICONST_0)
	op28 := mkOp(28, OP_IRETURN)

	ops := []*OpCode{op0, op1, op2, op3, op4, op5, op6, op11, op20, op21, op24, op25, op26, op27, op28}
	byOff := map[int]*OpCode{}
	for _, op := range ops {
		byOff[int(op.CurrentOffset)] = op
	}
	var merge int
	rw, ok := recoverPatternRegion(d2, ops, byOff, 6, []TypeSwitchLabel{{TypeName: "java.lang.String"}}, map[int]string{}, map[int]string{}, false, &merge)
	if !ok {
		t.Fatalf("recoverPatternRegion failed: %+v", rw)
	}
	if !strings.Contains(rw.Body, "-> true;") || !strings.Contains(rw.Body, "default -> false;") {
		t.Fatalf("expected boolean arm literals true/false, got:\n%s", rw.Body)
	}
}

func TestPatternReferenceLocalsDoesNotDoubleShortenNestedTypes(t *testing.T) {
	fc := &class_context.ClassContext{
		PackageName: "example",
		ClassName:   "Host",
	}

	d := &Decompiler{
		FunctionContext: fc,
		constantPoolGetter: func(idx int) values.JavaValue {
			if idx == 1 {
				return &values.JavaClassMember{
					Name:        "java/util/stream/Stream",
					Member:      "builder",
					Description: "()Ljava/util/stream/Stream$Builder;",
				}
			}
			return nil
		},
	}

	ops := []*OpCode{
		{CurrentOffset: 0, Instr: &Instruction{OpCode: OP_INVOKESTATIC}, Data: []byte{0x00, 0x01}},
		{CurrentOffset: 3, Instr: &Instruction{OpCode: OP_ASTORE_2}},
		{CurrentOffset: 4, Instr: &Instruction{OpCode: OP_ALOAD_2}},
		{CurrentOffset: 5, Instr: &Instruction{OpCode: OP_ASTORE_3}},
	}
	got := patternReferenceLocals(d, ops)
	if got[2] != "Stream.Builder" {
		t.Fatalf("slot 2 type = %q, want %q", got[2], "Stream.Builder")
	}
	if got[3] != "Stream.Builder" {
		t.Fatalf("slot 3 copy type = %q, want %q", got[3], "Stream.Builder")
	}
	imported := fc.GetAllImported()
	if slices.Contains(imported, "Stream.Builder") {
		t.Fatalf("bogus double-shortened import Stream.Builder registered: %v", imported)
	}
	if !slices.Contains(imported, "java.util.stream.Stream") {
		t.Fatalf("expected enclosing import java.util.stream.Stream, got: %v", imported)
	}
}
