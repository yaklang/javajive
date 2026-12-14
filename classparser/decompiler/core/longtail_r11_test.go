package core

import (
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	utils2 "github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestDiscardedArrayCreationMaterializesInsteadOfBareStatement(t *testing.T) {
	d := &Decompiler{}
	popOp := &OpCode{CurrentOffset: 10, Instr: &Instruction{OpCode: OP_POP}}
	sim := NewStackSimulation(NewEmptyStackEntry(), map[int]*values.JavaRef{}, utils2.NewRootVariableId())
	d.opcodeToSimulateStack = map[*OpCode]*StackSimulationImpl{popOp: sim}

	// Discarded array creation (`anewarray; pop`) is NOT a valid JLS §14.8 statement expression
	// and must be materialized into a local assignment instead of emitting bare `new String[2];`.
	arrNew := values.NewNewExpression(types.NewJavaArrayType(types.NewJavaClass("java.lang.String")))
	arrNew.Length = []values.JavaValue{values.NewJavaLiteral(2, types.NewJavaPrimer(types.JavaInteger))}
	if stmt := d.materializeDiscardedValue(popOp, arrNew); stmt == nil {
		t.Fatal("expected discarded array NewExpression to materialize into a local assignment")
	}

	// Non-array object creation (`new Object();`) remains a valid JLS §14.8 statement expression.
	objNew := values.NewNewExpression(types.NewJavaClass("java.lang.Object"))
	if stmt := d.materializeDiscardedValue(popOp, objNew); stmt != nil {
		t.Fatalf("expected non-array NewExpression to skip materialization, got %T", stmt)
	}
}

func TestRetainErasedFunctionalValueErasesParameterizedRaw(t *testing.T) {
	ctx := &class_context.ClassContext{}
	rawParam := types.NewParameterizedType("java.util.function.Function", []types.JavaType{
		types.NewJavaClass("java.lang.String"),
		types.NewJavaClass("java.lang.Integer"),
	})
	target := types.NewParameterizedType("java.util.function.Function", []types.JavaType{
		types.NewJavaClass("java.lang.Object"),
		types.NewJavaClass("java.lang.Integer"),
	})
	fnVal := values.NewCustomValue(
		func(*class_context.ClassContext) string { return "x -> 1" },
		func() types.JavaType { return target },
		nil,
	)
	got := retainErasedFunctionalValue(fnVal, rawParam, target)
	rendered := got.String(ctx)
	if !strings.HasPrefix(rendered, "(Function) (") && !strings.HasPrefix(rendered, "(java.util.function.Function) (") {
		t.Fatalf("expected raw erasure cast prefix, got %q", rendered)
	}
	if _, stillParam := types.AsParameterizedType(got.Type()); stillParam {
		t.Fatalf("retained functional value type stayed parameterized: %v", got.Type())
	}
}

func TestLambdaFIReturnPositionIncludesPrimitiveFunctionsAndOperators(t *testing.T) {
	for _, want := range []string{
		"java.util.function.IntFunction",
		"java.util.function.LongFunction",
		"java.util.function.DoubleFunction",
		"java.util.function.UnaryOperator",
		"java.util.function.BinaryOperator",
		"java.util.concurrent.Callable",
	} {
		if _, ok := lambdaFIReturnPosition[want]; !ok {
			t.Errorf("expected lambdaFIReturnPosition[%q] to be registered", want)
		}
	}
	if _, ok := lambdaFIReturnPosition["java.lang.Runnable"]; ok {
		t.Error("expected Runnable not to have a return-position type variable")
	}
}

func TestIfNodesFormSingleDecisionTreeRequiresAllMergeSources(t *testing.T) {
	// Switch expression where 2 constant arms jump straight to merge and 1 arm has an if/else.
	// The sole ifNode only reaches 2 of 4 merge predecessors and MUST NOT form a single decision tree.
	sw := &OpCode{Id: 1, CurrentOffset: 10, Instr: &Instruction{OpCode: OP_LOOKUPSWITCH}}
	arm1 := &OpCode{Id: 2, CurrentOffset: 20, Instr: &Instruction{OpCode: OP_GOTO}}
	arm2 := &OpCode{Id: 3, CurrentOffset: 24, Instr: &Instruction{OpCode: OP_GOTO}}
	ifOp := &OpCode{Id: 4, CurrentOffset: 30, Instr: &Instruction{OpCode: OP_IF_ICMPGE}}
	thenOp := &OpCode{Id: 5, CurrentOffset: 34, Instr: &Instruction{OpCode: OP_GOTO}}
	elseOp := &OpCode{Id: 6, CurrentOffset: 38, Instr: &Instruction{OpCode: OP_ICONST_0}}
	merge := &OpCode{Id: 7, CurrentOffset: 40, Instr: &Instruction{OpCode: OP_SASTORE}}

	sw.Target = []*OpCode{arm1, arm2, ifOp}
	arm1.Target = []*OpCode{merge}
	arm2.Target = []*OpCode{merge}
	ifOp.Target = []*OpCode{thenOp, elseOp}
	thenOp.Target = []*OpCode{merge}
	elseOp.Target = []*OpCode{merge}
	merge.Source = []*OpCode{arm1, arm2, thenOp, elseOp}

	if ifNodesFormSingleDecisionTree([]*OpCode{ifOp}, merge) {
		t.Fatal("single if inside one switch arm must not claim a multi-arm switch merge")
	}

	// Genuine nested ternary where root reaches all ifNodes and all 3 merge predecessors.
	outerIf := &OpCode{Id: 10, CurrentOffset: 10, Instr: &Instruction{OpCode: OP_IFEQ}}
	innerIf := &OpCode{Id: 11, CurrentOffset: 14, Instr: &Instruction{OpCode: OP_IFNE}}
	leaf1 := &OpCode{Id: 12, CurrentOffset: 18, Instr: &Instruction{OpCode: OP_GOTO}}
	leaf2 := &OpCode{Id: 13, CurrentOffset: 22, Instr: &Instruction{OpCode: OP_GOTO}}
	leaf3 := &OpCode{Id: 14, CurrentOffset: 26, Instr: &Instruction{OpCode: OP_ICONST_3}}
	ternMerge := &OpCode{Id: 15, CurrentOffset: 30, Instr: &Instruction{OpCode: OP_IRETURN}}

	outerIf.Target = []*OpCode{innerIf, leaf3}
	innerIf.Target = []*OpCode{leaf1, leaf2}
	leaf1.Target = []*OpCode{ternMerge}
	leaf2.Target = []*OpCode{ternMerge}
	leaf3.Target = []*OpCode{ternMerge}
	ternMerge.Source = []*OpCode{leaf1, leaf2, leaf3}

	if !ifNodesFormSingleDecisionTree([]*OpCode{innerIf, outerIf}, ternMerge) {
		t.Fatal("genuine nested ternary root must be accepted as a single decision tree")
	}
}

func TestJoinStackPhiTypesAndLowerAcyclicStackPhiPrimitives(t *testing.T) {
	b := types.NewJavaPrimer(types.JavaByte)
	s := types.NewJavaPrimer(types.JavaShort)
	c := types.NewJavaPrimer(types.JavaChar)
	i := types.NewJavaPrimer(types.JavaInteger)
	l := types.NewJavaPrimer(types.JavaLong)

	if got := joinStackPhiTypes(b, s, nil); got == nil || got.RawType().(*types.JavaPrimer).Name != types.JavaShort {
		t.Fatalf("byte+short: got %v, want short", got)
	}
	for _, pair := range [][2]types.JavaType{{c, i}, {i, c}, {b, i}, {s, i}, {b, c}, {s, c}} {
		got := joinStackPhiTypes(pair[0], pair[1], nil)
		if got == nil || got.RawType().(*types.JavaPrimer).Name != types.JavaInteger {
			t.Fatalf("%v+%v: got %v, want int", pair[0], pair[1], got)
		}
	}
	if got := joinStackPhiTypes(i, l, nil); got != nil {
		t.Fatalf("int+long must not join on JVM stack, got %v", got)
	}

	// Verify lowerAcyclicStackPhi handles char + bipush int arms cleanly.
	makeEdge := func(id int, pc uint16, val values.JavaValue) *OpCode {
		return &OpCode{
			Id:            id,
			CurrentOffset: pc,
			Instr:         &Instruction{OpCode: OP_GOTO},
			StackEntry:    &StackItem{value: val, parent: NewEmptyStackEntry()},
		}
	}
	charVal := values.NewJavaLiteral(34, types.NewJavaPrimer(types.JavaChar))
	intVal := values.NewJavaLiteral(10, types.NewJavaPrimer(types.JavaInteger))
	p1 := makeEdge(1, 10, charVal)
	p2 := makeEdge(2, 14, intVal)
	merge := &OpCode{Id: 3, CurrentOffset: 20, Instr: &Instruction{OpCode: OP_IRETURN}, Source: []*OpCode{p1, p2}}
	p1.Target = []*OpCode{merge}
	p2.Target = []*OpCode{merge}
	sim := NewStackSimulation(NewEmptyStackEntry(), map[int]*values.JavaRef{}, utils2.NewRootVariableId())
	d := &Decompiler{opcodeToSimulateStack: map[*OpCode]*StackSimulationImpl{merge: sim}}
	slot := values.NewSlotValue(charVal, charVal.Type())
	if !d.lowerAcyclicStackPhi(merge, slot) {
		t.Fatal("lowerAcyclicStackPhi declined char+int switch expression join")
	}
	if got := slot.Type().RawType().(*types.JavaPrimer).Name; got != types.JavaInteger {
		t.Fatalf("char+int phi type = %s, want int", got)
	}
	if len(d.effectfulStackPhiEdges) != 2 {
		t.Fatalf("expected 2 phi edge stores, got %d", len(d.effectfulStackPhiEdges))
	}

	// Verify lowerAcyclicStackPhi handles boolean + 0/1 int literal arms cleanly.
	boolRef := values.NewJavaRef(utils2.NewRootVariableId(), nil, types.NewJavaPrimer(types.JavaBoolean))
	zeroInt := values.NewJavaLiteral(0, types.NewJavaPrimer(types.JavaInteger))
	bp1 := makeEdge(4, 10, boolRef)
	bp2 := makeEdge(5, 14, zeroInt)
	bMerge := &OpCode{Id: 6, CurrentOffset: 20, Instr: &Instruction{OpCode: OP_IRETURN}, Source: []*OpCode{bp1, bp2}}
	bp1.Target = []*OpCode{bMerge}
	bp2.Target = []*OpCode{bMerge}
	d2 := &Decompiler{opcodeToSimulateStack: map[*OpCode]*StackSimulationImpl{bMerge: NewStackSimulation(NewEmptyStackEntry(), map[int]*values.JavaRef{}, utils2.NewRootVariableId())}}
	bSlot := values.NewSlotValue(zeroInt, zeroInt.Type())
	if !d2.lowerAcyclicStackPhi(bMerge, bSlot) {
		t.Fatal("lowerAcyclicStackPhi declined boolean+0/1 switch expression join")
	}
	if got := bSlot.Type().RawType().(*types.JavaPrimer).Name; got != types.JavaBoolean {
		t.Fatalf("boolean+0 phi type = %s, want boolean", got)
	}
	lit, ok := d2.effectfulStackPhiEdges[bp2].JavaValue.(*values.JavaLiteral)
	if !ok || lit.Data != false {
		t.Fatalf("expected 0 literal normalized to false, got %#v", d2.effectfulStackPhiEdges[bp2].JavaValue)
	}
}

func TestSingleUseStoreReachesOtherLoadScratchReuseAndFallback(t *testing.T) {
	store := &OpCode{Id: 0, CurrentOffset: 0, Instr: &Instruction{OpCode: OP_ISTORE_1}}
	branch := &OpCode{Id: 1, CurrentOffset: 2, Instr: &Instruction{OpCode: OP_IFEQ}}
	soleLoad := &OpCode{Id: 2, CurrentOffset: 5, Instr: &Instruction{OpCode: OP_ILOAD_1}}
	otherLoad := &OpCode{Id: 3, CurrentOffset: 8, Instr: &Instruction{OpCode: OP_ILOAD_1}}
	overwrite := &OpCode{Id: 4, CurrentOffset: 6, Instr: &Instruction{OpCode: OP_ISTORE_1}}

	store.Target = []*OpCode{branch}
	branch.Source = []*OpCode{store}
	branch.Target = []*OpCode{soleLoad, otherLoad}
	soleLoad.Source = []*OpCode{branch}
	otherLoad.Source = []*OpCode{branch}

	d := &Decompiler{opCodes: []*OpCode{store, branch, soleLoad, otherLoad, overwrite}}
	// First call: reaches otherLoad -> true (populates dense epoch stamp).
	if !d.singleUseStoreReachesOtherLoad(store, soleLoad, 1, nil) {
		t.Fatal("expected store to reach otherLoad")
	}
	// Second call after routing other branch through overwrite -> false (reuses epoch stamp cleanly).
	branch.Target = []*OpCode{soleLoad, overwrite}
	overwrite.Source = []*OpCode{branch}
	overwrite.Target = []*OpCode{otherLoad}
	otherLoad.Source = []*OpCode{overwrite}
	if d.singleUseStoreReachesOtherLoad(store, soleLoad, 1, nil) {
		t.Fatal("expected overwritten path not to reach otherLoad")
	}
	// Fallback path when opCodes have duplicate IDs (non-dense).
	dDup := &Decompiler{opCodes: []*OpCode{
		{Id: 0, CurrentOffset: 0, Instr: &Instruction{OpCode: OP_ISTORE_1}},
		{Id: 0, CurrentOffset: 2, Instr: &Instruction{OpCode: OP_ILOAD_1}},
	}}
	branch.Target = []*OpCode{soleLoad, otherLoad}
	otherLoad.Source = []*OpCode{branch}
	if !dDup.singleUseStoreReachesOtherLoad(store, soleLoad, 1, nil) {
		t.Fatal("expected map fallback to detect otherLoad when IDs are non-dense")
	}
}
