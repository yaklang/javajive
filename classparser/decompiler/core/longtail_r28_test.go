package core

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	utils2 "github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestLongtailR28LowerClosedStackPhiBooleanArmLiteralCoercion(t *testing.T) {
	runCase := func(t *testing.T, arm0Val, arm1Val, arm2Val values.JavaValue, slotInit values.JavaValue, returnType types.JavaType, retained bool) (bool, *Decompiler, *OpCode, *OpCode, *OpCode, *values.SlotValue) {
		t.Helper()
		empty := NewEmptyStackEntry()
		root := &OpCode{Id: 1, CurrentOffset: 10, Instr: &Instruction{OpCode: OP_IFNONNULL}, StackEntry: empty}
		innerBranch := &OpCode{Id: 2, CurrentOffset: 16, Instr: &Instruction{OpCode: OP_IFNONNULL}, StackEntry: empty}
		arm0 := &OpCode{Id: 3, CurrentOffset: 22, Instr: &Instruction{OpCode: OP_GOTO}, StackEntry: newStackItem(empty, arm0Val)}
		arm1 := &OpCode{Id: 4, CurrentOffset: 28, Instr: &Instruction{OpCode: OP_GOTO}, StackEntry: newStackItem(empty, arm1Val)}
		arm2 := &OpCode{Id: 5, CurrentOffset: 34, Instr: &Instruction{OpCode: OP_INVOKEINTERFACE}, StackEntry: newStackItem(empty, arm2Val)}
		merge := &OpCode{Id: 6, CurrentOffset: 40, Instr: &Instruction{OpCode: OP_IRETURN}}

		root.Target = []*OpCode{innerBranch, arm2}
		innerBranch.Source = []*OpCode{root}
		innerBranch.Target = []*OpCode{arm0, arm1}
		arm0.Source = []*OpCode{innerBranch}
		arm0.Target = []*OpCode{merge}
		arm1.Source = []*OpCode{innerBranch}
		arm1.Target = []*OpCode{merge}
		arm2.Source = []*OpCode{root}
		arm2.Target = []*OpCode{merge}
		merge.Source = []*OpCode{arm0, arm1, arm2}

		var funcType any
		if returnType != nil {
			funcType = types.NewJavaFuncType("()Z", nil, returnType)
		}
		ctx := &class_context.ClassContext{
			FunctionName:         "matches",
			FunctionType:         funcType,
			RetainUnprovedSource: retained,
		}
		sim := NewStackSimulation(empty, map[int]*values.JavaRef{}, utils2.NewRootVariableId())
		slot := values.NewSlotValue(slotInit, nil)
		d := &Decompiler{
			FunctionContext:       ctx,
			opCodes:               []*OpCode{root, innerBranch, arm0, arm1, arm2, merge},
			opcodeToSimulateStack: map[*OpCode]*StackSimulationImpl{merge: sim},
		}
		ok := d.lowerClosedStackPhi(merge, []*OpCode{root}, slot, false)
		return ok, d, arm0, arm1, arm2, slot
	}

	intType := types.NewJavaPrimer(types.JavaInteger)
	boolType := types.NewJavaPrimer(types.JavaBoolean)
	boolCall := &values.FunctionCallExpression{
		ClassName:    "demo/Checker",
		FunctionName: "conformsTo",
		Descriptor:   "(Ljava/lang/Object;)Z",
		Kind:         values.InvokeInterface,
		Object:       values.NewJavaRef(utils2.NewRootVariableId(), nil, types.NewJavaClass("demo.Checker")),
		Arguments:    []values.JavaValue{values.JavaNull},
		FuncType:     types.NewJavaFuncType("(Ljava/lang/Object;)Z", []types.JavaType{types.NewJavaClass("java.lang.Object")}, boolType),
	}

	// 1. Positive case in both strict Precision and RetainUnprovedSource modes:
	// slot.Type() was seeded from arm0's iconst_1 (JavaInteger), while arm2 produces JavaBoolean.
	for _, retained := range []bool{false, true} {
		for _, retType := range []types.JavaType{nil, boolType} {
			one := values.NewJavaLiteral(1, intType)
			zero := values.NewJavaLiteral(0, intType)
			ok, d, arm0, arm1, _, slot := runCase(t, one, zero, boolCall, one, retType, retained)
			if !ok {
				t.Fatalf("retained=%v retType=%v: expected lowerClosedStackPhi to coerce 0/1 literal arms to boolean", retained, retType)
			}
			p, isPrim := slot.Type().RawType().(*types.JavaPrimer)
			if !isPrim || p.Name != types.JavaBoolean {
				t.Fatalf("retained=%v: expected boolean merged slot type, got %v", retained, slot.Type())
			}
			lit0, ok0 := d.effectfulStackPhiEdges[arm0].JavaValue.(*values.JavaLiteral)
			lit1, ok1 := d.effectfulStackPhiEdges[arm1].JavaValue.(*values.JavaLiteral)
			if !ok0 || !ok1 || lit0.Data != true || lit1.Data != false {
				t.Fatalf("retained=%v: expected coerced true/false boolean literals, got %#v and %#v", retained, lit0, lit1)
			}
		}
	}

	// 2. Negative case: missing target type (nil slot without declared boolean return type) fails closed.
	oneMissing := values.NewJavaLiteral(1, intType)
	zeroMissing := values.NewJavaLiteral(0, intType)
	if ok, _, _, _, _, _ := runCase(t, oneMissing, zeroMissing, boolCall, nil, nil, false); ok {
		t.Fatal("untyped slot without declared boolean return consumer must fail closed")
	}

	// 3. Negative case: OP_IRETURN with declared int return type must not coerce to boolean.
	oneIntRet := values.NewJavaLiteral(1, intType)
	zeroIntRet := values.NewJavaLiteral(0, intType)
	if ok, _, _, _, _, _ := runCase(t, oneIntRet, zeroIntRet, boolCall, oneIntRet, intType, true); ok {
		t.Fatal("OP_IRETURN in int-returning method must not coerce boolean/int join to boolean")
	}

	// 4. Negative case: integer literal 2 cannot coerce to JavaBoolean.
	two := values.NewJavaLiteral(2, intType)
	zero := values.NewJavaLiteral(0, intType)
	if ok, _, _, _, _, _ := runCase(t, two, zero, boolCall, two, boolType, true); ok {
		t.Fatal("non-0/1 integer literal must fail closed against a boolean arm")
	}

	// 5. Negative case: arbitrary non-literal int variable cannot coerce to JavaBoolean.
	intVar := values.NewJavaRef(utils2.NewRootVariableId(), nil, intType)
	if ok, _, _, _, _, _ := runCase(t, intVar, zero, boolCall, intVar, boolType, true); ok {
		t.Fatal("non-literal int local must fail closed against a boolean arm")
	}

	// 6. Invariance: pure 0/1 integer arms with no boolean consumer or boolean arm stay JavaInteger.
	oneA := values.NewJavaLiteral(1, intType)
	zeroB := values.NewJavaLiteral(0, intType)
	oneC := values.NewJavaLiteral(1, intType)
	okInt, _, _, _, _, intSlot := runCase(t, oneA, zeroB, oneC, oneA, nil, false)
	if !okInt {
		t.Fatal("expected pure integer closed stack phi to succeed")
	}
	if p, isPrim := intSlot.Type().RawType().(*types.JavaPrimer); !isPrim || p.Name != types.JavaInteger {
		t.Fatalf("expected pure 0/1 integer join without boolean evidence to remain int, got %v", intSlot.Type())
	}
}
