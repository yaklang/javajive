package core

import (
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestLongtailR21LowerClosedStackPhiSafeTryAnchor(t *testing.T) {
	for _, tc := range []struct {
		name      string
		setup     func(merge, pop, root *OpCode)
		wantLower bool
	}{
		{
			name: "try_starts_strictly_after_merge_accepted",
			setup: func(merge, _, _ *OpCode) {
				tryStart := &OpCode{CurrentOffset: 41, Instr: &Instruction{OpCode: OP_ALOAD_0}}
				handler := &OpCode{CurrentOffset: 60, Instr: &Instruction{OpCode: OP_ASTORE_1}, IsCatch: true}
				merge.IsTryCatchParent = true
				merge.TryNode = tryStart
				merge.CatchNode = []*CatchNode{{OpCode: handler}}
			},
			wantLower: true,
		},
		{
			name: "missing_try_node_rejected",
			setup: func(merge, _, _ *OpCode) {
				merge.IsTryCatchParent = true
				merge.TryNode = nil
			},
			wantLower: false,
		},
		{
			name: "try_node_before_merge_rejected",
			setup: func(merge, pop, _ *OpCode) {
				merge.IsTryCatchParent = true
				merge.TryNode = pop
			},
			wantLower: false,
		},
		{
			name: "catch_handler_inside_region_rejected",
			setup: func(merge, pop, _ *OpCode) {
				tryStart := &OpCode{CurrentOffset: 41, Instr: &Instruction{OpCode: OP_ALOAD_0}}
				merge.IsTryCatchParent = true
				merge.TryNode = tryStart
				merge.CatchNode = []*CatchNode{{OpCode: pop}}
			},
			wantLower: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			merge := &OpCode{CurrentOffset: 40, Instr: &Instruction{OpCode: OP_ASTORE_2}}
			root := &OpCode{CurrentOffset: 1, Instr: &Instruction{OpCode: OP_IFEQ}}
			pop := &OpCode{CurrentOffset: 10, Instr: &Instruction{OpCode: OP_POP}, Source: []*OpCode{root}}
			left := &OpCode{CurrentOffset: 20, Instr: &Instruction{OpCode: OP_GOTO}, Source: []*OpCode{pop}, Target: []*OpCode{merge}}
			right := &OpCode{CurrentOffset: 30, Instr: &Instruction{OpCode: OP_ALOAD_1}, Source: []*OpCode{root}, Target: []*OpCode{merge}}
			root.Target = []*OpCode{pop, right}
			pop.Target = []*OpCode{left}
			merge.Source = []*OpCode{left, right}
			typ := types.NewJavaClass("java.lang.String")
			a := values.NewJavaLiteral("a", types.NewJavaPrimer(types.JavaString))
			b := values.NewFunctionCallExpression(nil, &values.JavaClassMember{Name: "demo.Factory", Member: "text", Description: "()Ljava/lang/String;"}, types.NewJavaFuncType("", nil, typ))
			pop.stackConsumed = []values.JavaValue{b}
			left.StackEntry = newStackItem(NewEmptyStackEntry(), a)
			right.StackEntry = newStackItem(NewEmptyStackEntry(), b)
			slot := values.NewSlotValue(a, a.Type())
			tc.setup(merge, pop, root)
			d := &Decompiler{opcodeToSimulateStack: map[*OpCode]*StackSimulationImpl{merge: NewStackSimulation(NewEmptyStackEntry(), nil, utils.NewRootVariableId())}}
			if got := d.lowerEffectfulStackPhi(merge, []*OpCode{root}, slot); got != tc.wantLower {
				t.Fatalf("lowerEffectfulStackPhi = %v, want %v", got, tc.wantLower)
			}
		})
	}
}

func TestLongtailR21ForwardingLambdaArgCastNarrowing(t *testing.T) {
	// Direct unit check on t19ForwardingArgCastDesc.
	cases := []struct {
		impl, inst, want string
	}{
		{"Ljava/lang/Object;", "I", "Ljava/lang/Integer;"},
		{"Ljava/lang/Object;", "J", "Ljava/lang/Long;"},
		{"Ljava/lang/Object;", "D", "Ljava/lang/Double;"},
		{"Ljava/lang/Object;", "F", "Ljava/lang/Float;"},
		{"Ljava/lang/Object;", "Z", "Ljava/lang/Boolean;"},
		{"Ljava/lang/Object;", "B", "Ljava/lang/Byte;"},
		{"Ljava/lang/Object;", "S", "Ljava/lang/Short;"},
		{"Ljava/lang/Object;", "C", "Ljava/lang/Character;"},
		{"Ljava/lang/Object;", "Ljava/lang/String;", "Ljava/lang/String;"},
		{"Ljava/lang/Object;", "Ljava/lang/Object;", "Ljava/lang/Object;"},
		{"Ljava/lang/Number;", "I", "Ljava/lang/Number;"},
	}
	for _, tc := range cases {
		if got := t19ForwardingArgCastDesc(tc.impl, tc.inst); got != tc.want {
			t.Fatalf("t19ForwardingArgCastDesc(%q, %q) = %q, want %q", tc.impl, tc.inst, got, tc.want)
		}
	}

	// End-to-end check on t19PrimitiveUnboxingForwardingLambda:
	// IntUnaryOperator -> impl Sub.apply(Ljava/lang/Object;)Ljava/lang/Object; with inst (I)I
	// must render `(fl0) -> (Integer)(recv.apply((Integer)(fl0)))` under RetainUnprovedSource
	// and return nil in strict Precision mode.
	recv := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("demo.IntCache"))
	recv.Id.SetName("cache")
	impl := &values.JavaClassMember{
		RefKind:     RefInvokeVirtual,
		Name:        "demo/Cache",
		Member:      "apply",
		Description: "(Ljava/lang/Object;)Ljava/lang/Object;",
	}
	mt := values.NewJavaLiteral("(I)I", types.NewJavaPrimer(types.JavaString))
	staticArgs := []values.JavaValue{mt, impl, mt}
	resType := types.NewJavaClass("java.util.function.IntUnaryOperator")

	dStrict := &Decompiler{RetainUnprovedSource: false, FunctionContext: &class_context.ClassContext{ClassName: "demo.Main"}}
	if got := t19PrimitiveUnboxingForwardingLambda(dStrict, staticArgs, impl, []values.JavaValue{recv}, resType); got != nil {
		t.Fatalf("strict Precision mode must not build retained forwarding lambda, got %q", got.String(dStrict.FunctionContext))
	}

	dRetain := &Decompiler{RetainUnprovedSource: true, FunctionContext: &class_context.ClassContext{ClassName: "demo.Main", RetainUnprovedSource: true}}
	got := t19PrimitiveUnboxingForwardingLambda(dRetain, staticArgs, impl, []values.JavaValue{recv}, resType)
	if got == nil {
		t.Fatal("expected forwarding lambda under RetainUnprovedSource")
	}
	rendered := got.String(dRetain.FunctionContext)
	if !strings.Contains(rendered, "cache.apply((Integer)(fl0))") {
		t.Fatalf("expected boxed Integer argument cast, got %q", rendered)
	}
}
