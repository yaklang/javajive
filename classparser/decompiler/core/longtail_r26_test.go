package core

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	utils2 "github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestLongtailR26ClosedInnerCatchAndForcedAcyclicStackPhi(t *testing.T) {
	// 1. Closed single-arm inner try/catch strictly inside (dom, merge) must NOT
	// be treated as an unclosed catch ancestor owning merge.
	dom := &OpCode{Id: 1, CurrentOffset: 10, Instr: &Instruction{OpCode: OP_IFNONNULL}}
	tryParent := &OpCode{Id: 2, CurrentOffset: 20, Instr: &Instruction{OpCode: OP_NOP}, IsTryCatchParent: true}
	tryEnd := &OpCode{Id: 3, CurrentOffset: 40, Instr: &Instruction{OpCode: OP_GOTO}}
	catchEntry := &OpCode{Id: 4, CurrentOffset: 44, Instr: &Instruction{OpCode: OP_ASTORE}, IsCatch: true}
	catchEnd := &OpCode{Id: 5, CurrentOffset: 56, Instr: &Instruction{OpCode: OP_ASTORE}}
	innerJoin := &OpCode{Id: 6, CurrentOffset: 60, Instr: &Instruction{OpCode: OP_ALOAD}}
	arm0End := &OpCode{Id: 7, CurrentOffset: 68, Instr: &Instruction{OpCode: OP_GOTO}}
	arm1End := &OpCode{Id: 8, CurrentOffset: 72, Instr: &Instruction{OpCode: OP_ALOAD}}
	merge := &OpCode{Id: 9, CurrentOffset: 80, Instr: &Instruction{OpCode: OP_CHECKCAST}}

	tryParent.TryNode = tryEnd
	tryParent.CatchNode = []*CatchNode{{StartIndex: 20, EndIndex: 40, OpCode: catchEntry}}

	dom.Target = []*OpCode{tryParent, arm1End}
	tryParent.Source = []*OpCode{dom}
	tryParent.Target = []*OpCode{tryEnd, catchEntry}
	tryEnd.Source = []*OpCode{tryParent}
	tryEnd.Target = []*OpCode{innerJoin}
	catchEntry.Source = []*OpCode{tryParent}
	catchEntry.Target = []*OpCode{catchEnd}
	catchEnd.Source = []*OpCode{catchEntry}
	catchEnd.Target = []*OpCode{innerJoin}
	innerJoin.Source = []*OpCode{tryEnd, catchEnd}
	innerJoin.Target = []*OpCode{arm0End}
	arm0End.Source = []*OpCode{innerJoin}
	arm0End.Target = []*OpCode{merge}
	arm1End.Source = []*OpCode{dom}
	arm1End.Target = []*OpCode{merge}
	merge.Source = []*OpCode{arm0End, arm1End}

	if acyclicPhiHasCatchAncestor(merge) {
		t.Fatal("closed single-arm inner try/catch strictly between dom and merge was misclassified as unclosed")
	}

	// If the try/catch spans both arms of merge (tryParent reaches arm0End and arm1End),
	// it owns merge and MUST report a catch ancestor (fail closed).
	unclosedMerge := &OpCode{Id: 10, CurrentOffset: 60, Instr: &Instruction{OpCode: OP_CHECKCAST}, Source: []*OpCode{tryEnd, catchEnd}}
	if !acyclicPhiHasCatchAncestor(unclosedMerge) {
		t.Fatal("unclosed try/catch joining normal and catch arms directly must report catch ancestor")
	}

	// 2. lowerForcedAcyclicStackPhi: boolean + 0/1 literal normalization and strict Precision prefix guard.
	empty := NewEmptyStackEntry()
	loopHeader := &OpCode{Id: 20, CurrentOffset: 16, Instr: &Instruction{OpCode: OP_IFEQ}}
	loopFail := &OpCode{
		Id:            21,
		CurrentOffset: 30,
		Instr:         &Instruction{OpCode: OP_GOTO},
		StackEntry:    &StackItem{value: values.NewJavaLiteral(0, types.NewJavaPrimer(types.JavaInteger)), parent: empty, depth: 1},
	}
	loopPass := &OpCode{
		Id:            22,
		CurrentOffset: 34,
		Instr:         &Instruction{OpCode: OP_ICONST_1},
		StackEntry:    &StackItem{value: values.NewJavaLiteral(1, types.NewJavaPrimer(types.JavaInteger)), parent: empty, depth: 1},
	}
	retMerge := &OpCode{Id: 23, CurrentOffset: 36, Instr: &Instruction{OpCode: OP_IRETURN}, Source: []*OpCode{loopFail, loopPass}}
	loopFail.Target = []*OpCode{retMerge}
	loopPass.Target = []*OpCode{retMerge}
	loopHeader.Target = []*OpCode{loopPass, loopFail}
	loopFail.Source = []*OpCode{loopHeader}
	loopPass.Source = []*OpCode{loopHeader}

	sim := NewStackSimulation(NewEmptyStackEntry(), map[int]*values.JavaRef{}, utils2.NewRootVariableId())
	d := &Decompiler{
		FunctionContext:       &class_context.ClassContext{FunctionName: "allMatch", RetainUnprovedSource: false},
		opcodeToSimulateStack: map[*OpCode]*StackSimulationImpl{retMerge: sim},
		opCodes:               []*OpCode{loopHeader, loopFail, loopPass, retMerge},
	}
	slot := values.NewSlotValue(loopFail.StackEntry.value, types.NewJavaPrimer(types.JavaBoolean))
	if !d.lowerForcedAcyclicStackPhi(retMerge, slot) {
		t.Fatal("lowerForcedAcyclicStackPhi declined valid forward boolean join")
	}
	if len(d.effectfulStackPhiEdges) != 2 {
		t.Fatalf("expected 2 synthesized edge stores, got %d", len(d.effectfulStackPhiEdges))
	}
	if lit, ok := d.effectfulStackPhiEdges[loopPass].JavaValue.(*values.JavaLiteral); !ok || lit.Data != true {
		t.Fatalf("expected literal 1 coerced to true, got %#v", d.effectfulStackPhiEdges[loopPass].JavaValue)
	}

	// Non-empty stack prefix carrying a reference join must decline in strict Precision mode
	// (RetainUnprovedSource: false) and succeed only when RetainUnprovedSource is true.
	sharedPrefixWord := values.NewJavaRef(utils2.NewRootVariableId(), nil, types.NewJavaClass("java.lang.Object"))
	nonEmptyPrefix := &StackItem{value: sharedPrefixWord, parent: empty, depth: 1}
	refValA := values.NewJavaRef(utils2.NewRootVariableId(), nil, types.NewJavaClass("java.lang.String"))
	refValB := values.NewJavaRef(utils2.NewRootVariableId(), nil, types.NewJavaClass("java.lang.String"))
	refPredA := &OpCode{
		Id:            30,
		CurrentOffset: 12,
		Instr:         &Instruction{OpCode: OP_GOTO},
		StackEntry:    &StackItem{value: refValA, parent: nonEmptyPrefix, depth: 2},
	}
	refPredB := &OpCode{
		Id:            31,
		CurrentOffset: 16,
		Instr:         &Instruction{OpCode: OP_ALOAD},
		StackEntry:    &StackItem{value: refValB, parent: nonEmptyPrefix, depth: 2},
	}
	refMerge := &OpCode{Id: 32, CurrentOffset: 20, Instr: &Instruction{OpCode: OP_INVOKEVIRTUAL}, Source: []*OpCode{refPredA, refPredB}}
	refPredA.Target = []*OpCode{refMerge}
	refPredB.Target = []*OpCode{refMerge}

	strictD := &Decompiler{
		FunctionContext:       &class_context.ClassContext{FunctionName: "StrictTest", RetainUnprovedSource: false},
		opcodeToSimulateStack: map[*OpCode]*StackSimulationImpl{refMerge: NewStackSimulation(NewEmptyStackEntry(), map[int]*values.JavaRef{}, utils2.NewRootVariableId())},
		opCodes:               []*OpCode{refPredA, refPredB, refMerge},
	}
	refSlot := values.NewSlotValue(refValA, refValA.Type())
	if strictD.lowerForcedAcyclicStackPhi(refMerge, refSlot) {
		t.Fatal("strict Precision mode must reject reference forced stack phi above non-empty stack prefix")
	}

	retainedD := &Decompiler{
		FunctionContext:       &class_context.ClassContext{FunctionName: "RetainedTest", RetainUnprovedSource: true},
		opcodeToSimulateStack: map[*OpCode]*StackSimulationImpl{refMerge: NewStackSimulation(NewEmptyStackEntry(), map[int]*values.JavaRef{}, utils2.NewRootVariableId())},
		opCodes:               []*OpCode{refPredA, refPredB, refMerge},
	}
	if !retainedD.lowerForcedAcyclicStackPhi(refMerge, values.NewSlotValue(refValA, refValA.Type())) {
		t.Fatal("RetainUnprovedSource mode should admit reference forced stack phi above identical stack prefix")
	}
}
