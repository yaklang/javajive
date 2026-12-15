package core

import (
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	utils2 "github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	"github.com/yaklang/javajive/internal/omap"
)

// TestT21TypeSwitchConstantStringAndIntegerLabels verifies Java 21 JEP 441
// SwitchBootstraps.typeSwitch support for String and Integer constant case
// labels alongside Class and null labels, and confirms recoverPatternRegion
// declines constant-label switches cleanly in favor of the index expression.
func TestT21TypeSwitchConstantStringAndIntegerLabels(t *testing.T) {
	intT := types.NewJavaPrimer(types.JavaInteger)
	strT := types.NewJavaPrimer(types.JavaString)
	objT := types.NewJavaClass("java.lang.Object")

	sel := values.NewJavaRef(utils2.NewRootVariableId(), nil, objT)
	sel.VarUid = "selector"
	rst := values.NewJavaLiteral(0, intT)

	req := CallSiteRequest{
		Identity:           IdentityTypeSwitch,
		CallSiteName:       "typeSwitch",
		CallSiteDescriptor: "(Ljava/lang/Object;I)I",
		StaticArgs: []values.JavaValue{
			values.NewJavaLiteral("alpha", strT),
			values.NewJavaLiteral(42, intT),
			values.NewJavaClassValue(types.NewJavaClass("java.lang.String")),
		},
		DynamicArgs:         []values.JavaValue{rst, sel},
		TargetSourceVersion: 21,
		ClassMajor:          65,
	}

	labels, err := ParseTypeSwitchLabels(req.StaticArgs)
	if err != nil {
		t.Fatalf("ParseTypeSwitchLabels: %v", err)
	}
	if len(labels) != 3 || labels[0].StringLiteral == nil || !labels[1].HasIntConst || labels[1].IntConst != 42 || labels[2].TypeName != "java.lang.String" {
		t.Fatalf("unexpected parsed labels: %+v", labels)
	}

	res := DispatchInvokeDynamic(req, nil, nil, intT)
	if res.Status != "" || res.Value == nil {
		t.Fatalf("DispatchInvokeDynamic failed: %+v", res)
	}
	rendered := res.Value.String(&class_context.ClassContext{})
	for _, want := range []string{
		`"alpha".equals(`,
		`instanceof Number && ((Number)(`,
		`.intValue() == 42`,
		`instanceof Character && ((Character)(`,
		`.charValue() == 42`,
		`instanceof String`,
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("rendered typeSwitch index missing %q:\n%s", want, rendered)
		}
	}

	// Empty string literal must remain a String constant label, not a null label.
	emptyLabels, err := ParseTypeSwitchLabels([]values.JavaValue{values.NewJavaLiteral("", strT)})
	if err != nil {
		t.Fatalf("ParseTypeSwitchLabels(empty string): %v", err)
	}
	if len(emptyLabels) != 1 || emptyLabels[0].IsNull || emptyLabels[0].StringLiteral == nil {
		t.Fatalf("empty String constant label misclassified: %+v", emptyLabels)
	}

	// Unsupported static label kind (e.g. double) must still fail closed.
	if _, err := ParseTypeSwitchLabels([]values.JavaValue{values.NewJavaLiteral(3.14, types.NewJavaPrimer(types.JavaDouble))}); err == nil {
		t.Fatal("unsupported double typeSwitch label must be rejected")
	}

	// Pattern recovery declines constant-label switches cleanly so the index expression is used.
	casesMap := omap.NewEmptyOrderedMap[int, int32]()
	casesMap.Set(0, 12)
	op0 := &OpCode{Id: 0, CurrentOffset: 0, Instr: &Instruction{OpCode: OP_ALOAD_0, Length: 1}}
	op1 := &OpCode{Id: 1, CurrentOffset: 1, Instr: &Instruction{OpCode: OP_ASTORE_1, Length: 1}}
	op2 := &OpCode{Id: 2, CurrentOffset: 2, Instr: &Instruction{OpCode: OP_ICONST_0, Length: 1}}
	op3 := &OpCode{Id: 3, CurrentOffset: 3, Instr: &Instruction{OpCode: OP_ISTORE_2, Length: 1}}
	op4 := &OpCode{Id: 4, CurrentOffset: 4, Instr: &Instruction{OpCode: OP_ALOAD_1, Length: 1}}
	op5 := &OpCode{Id: 5, CurrentOffset: 5, Instr: &Instruction{OpCode: OP_ILOAD_2, Length: 1}}
	indyOp := &OpCode{Id: 6, CurrentOffset: 6, Instr: &Instruction{OpCode: OP_INVOKEDYNAMIC, Length: 5}}
	swOp := &OpCode{
		Id:                  7,
		CurrentOffset:       11,
		Instr:               &Instruction{OpCode: OP_TABLESWITCH, Length: 1},
		SwitchJmpCase:       casesMap,
		SwitchDefaultOffset: 16,
	}
	arm0 := &OpCode{Id: 8, CurrentOffset: 12, Instr: &Instruction{OpCode: OP_ICONST_1, Length: 1}}
	goto0 := &OpCode{Id: 9, CurrentOffset: 13, Instr: &Instruction{OpCode: OP_GOTO, Length: 3}, Data: []byte{0x00, 7}}
	armDef := &OpCode{Id: 10, CurrentOffset: 16, Instr: &Instruction{OpCode: OP_ICONST_0, Length: 1}}
	gotoDef := &OpCode{Id: 11, CurrentOffset: 17, Instr: &Instruction{OpCode: OP_GOTO, Length: 3}, Data: []byte{0x00, 3}}
	mergeOp := &OpCode{Id: 12, CurrentOffset: 20, Instr: &Instruction{OpCode: OP_IRETURN, Length: 1}}
	ops := []*OpCode{op0, op1, op2, op3, op4, op5, indyOp, swOp, arm0, goto0, armDef, gotoDef, mergeOp}
	byOff := make(map[int]*OpCode, len(ops))
	for _, op := range ops {
		byOff[int(op.CurrentOffset)] = op
	}
	dec := NewDecompiler(nil, nil)
	dec.FunctionType = types.NewJavaFuncType("match", []types.JavaType{objT}, intT)
	pw, ok := recoverPatternRegion(dec, ops, byOff, 6, labels, map[int]string{0: "sel"}, map[int]string{0: "java.lang.Object"}, false, nil)
	if ok || !strings.Contains(pw.Reason, "constant") {
		t.Fatalf("expected constant typeSwitch label to decline pattern recovery, got ok=%v reason=%q", ok, pw.Reason)
	}
}

// TestT18ConcatExactLeftToRightInertOrder verifies that t18ConcatAdapter
// accepts multi-operand effectful concats whenever no non-inert conversion
// (Object.toString()) precedes a later non-pure operand, while still rejecting
// any non-inert conversion followed by a later non-pure operand.
func TestT18ConcatExactLeftToRightInertOrder(t *testing.T) {
	strT := types.NewJavaPrimer(types.JavaString)
	objT := types.NewJavaClass("java.lang.Object")

	makeCall := func(name string, ret types.JavaType) values.JavaValue {
		return &values.FunctionCallExpression{
			Kind:         values.InvokeStatic,
			IsStatic:     true,
			ClassName:    "example.Helper",
			FunctionName: name,
			Descriptor:   "()Ljava/lang/Object;",
			FuncType:     types.NewJavaFuncType(name, nil, ret),
		}
	}
	effStr := makeCall("firstStr", strT)
	effObj := makeCall("secondObj", objT)
	pureStr := values.NewJavaLiteral("tail", strT)

	// Case 1: inert String effectful call followed by trailing non-inert Object effectful call.
	// Note DynamicArgs are stored in stack-pop order (right-to-left), so DynamicArgs = [second, first].
	reqOK1 := CallSiteRequest{
		Identity:            IdentityMakeConcatWithConstants,
		CallSiteName:        "makeConcatWithConstants",
		CallSiteDescriptor:  "(Ljava/lang/String;Ljava/lang/Object;)Ljava/lang/String;",
		StaticArgs:          []values.JavaValue{values.NewJavaLiteral("\u0001:\u0001", strT)},
		DynamicArgs:         []values.JavaValue{effObj, effStr},
		TargetSourceVersion: 17,
		ClassMajor:          61,
	}
	if res := DispatchInvokeDynamic(reqOK1, nil, nil, strT); res.Status != "" || res.Value == nil {
		t.Fatalf("inert String before trailing effectful Object should succeed, got %+v", res)
	}

	// Case 2: non-inert Object followed by a pure String literal (no later side effects).
	reqOK2 := CallSiteRequest{
		Identity:            IdentityMakeConcatWithConstants,
		CallSiteName:        "makeConcatWithConstants",
		CallSiteDescriptor:  "(Ljava/lang/Object;Ljava/lang/String;)Ljava/lang/String;",
		StaticArgs:          []values.JavaValue{values.NewJavaLiteral("\u0001:\u0001", strT)},
		DynamicArgs:         []values.JavaValue{pureStr, effObj},
		TargetSourceVersion: 17,
		ClassMajor:          61,
	}
	if res := DispatchInvokeDynamic(reqOK2, nil, nil, strT); res.Status != "" || res.Value == nil {
		t.Fatalf("effectful Object followed only by pure literal should succeed, got %+v", res)
	}

	// Case 3: non-inert Object followed by a later non-pure String call must remain rejected.
	reqReject := CallSiteRequest{
		Identity:            IdentityMakeConcatWithConstants,
		CallSiteName:        "makeConcatWithConstants",
		CallSiteDescriptor:  "(Ljava/lang/Object;Ljava/lang/String;)Ljava/lang/String;",
		StaticArgs:          []values.JavaValue{values.NewJavaLiteral("\u0001:\u0001", strT)},
		DynamicArgs:         []values.JavaValue{effStr, effObj},
		TargetSourceVersion: 17,
		ClassMajor:          61,
	}
	if res := DispatchInvokeDynamic(reqReject, nil, nil, strT); res.Status != "unsupported" {
		t.Fatalf("non-inert Object before later effectful operand must be rejected, got %+v", res)
	}
}

// TestOpEndAthrowWithLiveStackDoesNotCorruptLoopHeader verifies that when a
// loop body executes `athrow` with live operand-stack items (e.g. array ref and
// index pushed for `arr[i] = switch(...) { ... }` throwing on default) and the
// loop exit returns normally into synthetic OP_END, OP_END is never treated as
// a value-ternary merge for the enclosing loop header condition.
func TestOpEndAthrowWithLiveStackDoesNotCorruptLoopHeader(t *testing.T) {
	// static int[] f(int[] arr, int n, int flag, RuntimeException ex)
	//   int i = 0;
	//   while (i < n) {
	//     // push arr, i onto stack before branching to athrow vs storing
	//     arr[i] = (flag != 0) ? 1 : throw ex;
	//     i++;
	//   }
	//   return arr;
	//
	// Bytecode offsets:
	//   0: iconst_0
	//   1: istore 4            (2 bytes: 0x36, 0x04)
	//   3: iload 4             (2 bytes: 0x15, 0x04)
	//   5: iload_1             (1 byte)
	//   6: if_icmpge +22 -> 28 (3 bytes: 0xa2, 0x00, 0x16)
	//   9: aload_0             (1 byte)
	//  10: iload 4             (2 bytes: 0x15, 0x04)
	//  12: iload_2             (1 byte)
	//  13: ifne +5 -> 18       (3 bytes: 0x9a, 0x00, 0x05)
	//  16: aload_3             (1 byte)
	//  17: athrow              (1 byte) -> live stack below ex is [arr, i], jumps to OP_END!
	//  18: iconst_1            (1 byte)
	//  19: iastore             (1 byte)
	//  20: iinc 4, 1           (3 bytes: 0x84, 0x04, 0x01)
	//  23: goto -20 -> 3       (3 bytes: 0xa7, 0xff, 0xec)
	//  26: nop                 (unused padding removed; target is 26)
	// Let's keep exact offsets without padding:
	//  23: goto -20 -> 3       (bytes 23,24,25)
	//  26: aload_0             (1 byte) -> so if_icmpge at 6 needs +20 (0x00, 0x14) -> 26
	//  27: areturn             (1 byte)
	code := []byte{
		OP_ICONST_0,  // 0
		OP_ISTORE, 4, // 1..2
		OP_ILOAD, 4, // 3..4
		OP_ILOAD_1,             // 5
		OP_IF_ICMPGE, 0x00, 20, // 6..8 -> 26
		OP_ALOAD_0,  // 9
		OP_ILOAD, 4, // 10..11
		OP_ILOAD_2,       // 12
		OP_IFNE, 0x00, 5, // 13..15 -> 18
		OP_ALOAD_3,    // 16
		OP_ATHROW,     // 17
		OP_ICONST_1,   // 18
		OP_IASTORE,    // 19
		OP_IINC, 4, 1, // 20..22
		OP_GOTO, 0xff, 0xec, // 23..25 -> 3
		OP_ALOAD_0, // 26
		OP_ARETURN, // 27
	}

	intArrT := types.NewJavaArrayType(types.NewJavaPrimer(types.JavaInteger))
	intT := types.NewJavaPrimer(types.JavaInteger)
	exT := types.NewJavaClass("java.lang.RuntimeException")
	fnType := types.NewJavaFuncType("fill", []types.JavaType{intArrT, intT, intT, exT}, intArrT)

	d := NewDecompiler(code, nil)
	d.FunctionContext.ClassName = "example.LoopAthrow"
	d.FunctionContext.FunctionName = "fill"
	d.FunctionContext.IsStatic = true
	d.FunctionType = fnType
	d.FunctionContext.FunctionType = fnType

	if err := d.ParseOpcode(); err != nil {
		t.Fatalf("ParseOpcode: %v", err)
	}
	if err := d.ScanJmp(); err != nil {
		t.Fatalf("ScanJmp: %v", err)
	}
	if err := d.DropUnreachableOpcode(); err != nil {
		t.Fatalf("DropUnreachableOpcode: %v", err)
	}
	if _, err := d.BuildSemanticCFG(); err != nil {
		t.Fatalf("BuildSemanticCFG: %v", err)
	}
	if err := d.CalcOpcodeStackInfo(); err != nil {
		t.Fatalf("CalcOpcodeStackInfo: %v", err)
	}

	for ifOp, arms := range d.ternaryArmResults {
		if ifOp != nil && ifOp.CurrentOffset == 6 && len(arms) > 0 {
			t.Fatalf("loop header if_icmpge at PC 6 was falsely absorbed into a ternary at OP_END: %+v", arms)
		}
	}
}
