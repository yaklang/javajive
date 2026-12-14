package rewriter

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestFinallyStripTrailingPrimaryRethrowsNestedConditional(t *testing.T) {
	primary := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.lang.Throwable"))
	primary.IsParam = true
	cond := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaPrimer(types.JavaBoolean))
	cond.IsParam = true

	rethrowOuter := statements.NewThrowStatement(primary)
	rethrowOuter.HasOriginPC, rethrowOuter.OriginPC = true, 40
	rethrowInner := statements.NewThrowStatement(primary)
	rethrowInner.HasOriginPC, rethrowInner.OriginPC = true, 36
	callStmt := statements.NewExpressionStatement(numericConversionCall(32))

	body := []statements.Statement{
		&statements.IfStatement{
			Condition: cond,
			IfBody:    []statements.Statement{callStmt},
			ElseBody:  []statements.Statement{rethrowInner},
		},
		rethrowOuter,
	}
	cleanup, ok := finallyHandlerCleanup(body, primary, [][2]int{{10, 30}})
	if !ok || len(cleanup) != 1 {
		t.Fatalf("expected nested primary rethrow stripped, ok=%v len=%d", ok, len(cleanup))
	}
	ifStmt, ok := cleanup[0].(*statements.IfStatement)
	if !ok || len(ifStmt.IfBody) != 1 || len(ifStmt.ElseBody) != 0 {
		t.Fatalf("expected ElseBody primary rethrow stripped without touching IfBody, got %#v", cleanup[0])
	}
	// Original AST must not be mutated.
	origIf := body[0].(*statements.IfStatement)
	if len(origIf.ElseBody) != 1 {
		t.Fatal("stripTrailingPrimaryRethrows mutated original IfStatement")
	}
}

func TestFinallyFactorCommonConditionalExitTransfer(t *testing.T) {
	cond := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaPrimer(types.JavaBoolean))
	cond.IsParam = true
	callStmt := statements.NewExpressionStatement(numericConversionCall(32))

	ifWithBreaks := &statements.IfStatement{
		Condition: cond,
		IfBody:    []statements.Statement{callStmt, statements.NewSourceTransferStatement("break", "OUTER")},
		ElseBody:  []statements.Statement{statements.NewSourceTransferStatement("break", "OUTER")},
	}
	factored, lifted := factorCommonConditionalExitTransfer(ifWithBreaks, 0, nil, 0)
	if lifted == nil {
		t.Fatal("expected identical exiting labeled break to be factored")
	}
	kind, label, ok := lifted.SourceTransferProtocol()
	if !ok || kind != "break" || label != "OUTER" {
		t.Fatalf("unexpected lifted transfer: kind=%q label=%q ok=%v", kind, label, ok)
	}
	resIf := factored.(*statements.IfStatement)
	if len(resIf.IfBody) != 1 || len(resIf.ElseBody) != 0 {
		t.Fatalf("expected break stripped from both arms, got if=%d else=%d", len(resIf.IfBody), len(resIf.ElseBody))
	}

	// Mismatched labels must not be factored.
	mismatched := &statements.IfStatement{
		Condition: cond,
		IfBody:    []statements.Statement{statements.NewSourceTransferStatement("break", "A")},
		ElseBody:  []statements.Statement{statements.NewSourceTransferStatement("break", "B")},
	}
	if _, lifted := factorCommonConditionalExitTransfer(mismatched, 0, nil, 0); lifted != nil {
		t.Fatal("mismatched break labels must not be factored")
	}
	// Transfer targeting an internal loop label does not exit the finally region.
	if _, lifted := factorCommonConditionalExitTransfer(ifWithBreaks, 1, []string{"OUTER"}, 0); lifted != nil {
		t.Fatal("internal loop label transfer must not be hoisted as region exit")
	}
}

func TestFinallyInternalSwitchCoveredWithScopes(t *testing.T) {
	selector := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaPrimer(types.JavaInteger))
	selector.IsParam = true
	cond := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaPrimer(types.JavaBoolean))
	cond.IsParam = true
	covered := func(pc int) bool { return pc >= 10 && pc < 30 }

	// Labeled switch containing an internal while loop with internal continue/break and an internal try-catch.
	sw := &statements.SwitchStatement{
		Label: "SW_1",
		Value: selector,
		Cases: []*statements.CaseItem{
			{
				IntValue: 1,
				Body: []statements.Statement{
					statements.NewWhileStatement(cond, []statements.Statement{
						statements.NewExpressionStatement(numericConversionCall(14)),
						statements.NewSourceTransferStatement("continue", ""),
					}),
					statements.NewSourceTransferStatement("break", "SW_1"),
				},
			},
			{
				IntValue: 2,
				Body: []statements.Statement{
					&statements.TryCatchStatement{
						TryBody:     []statements.Statement{statements.NewExpressionStatement(numericConversionCall(18))},
						Exception:   []*values.JavaRef{values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.lang.Exception"))},
						CatchBodies: [][]statements.Statement{{statements.NewExpressionStatement(numericConversionCall(22))}},
						Handlers:    []statements.CatchHandler{{EntryPC: 20}},
					},
					statements.NewSourceTransferStatement("break", ""),
				},
			},
		},
	}

	pStrict := finallyProof{remaining: 256}
	if pStrict.internalSwitchCovered(sw, covered) {
		t.Fatal("strict internalSwitchCovered must keep rejecting labeled switches / nested loops")
	}
	pScoped := finallyProof{remaining: 256}
	if !pScoped.internalSwitchCoveredWithScopes(sw, covered) {
		t.Fatal("internalSwitchCoveredWithScopes rejected valid labeled switch with internal loop and try-catch")
	}

	// Uncovered handler EntryPC must be rejected.
	sw.Cases[1].Body[0].(*statements.TryCatchStatement).Handlers[0].EntryPC = 35
	pBad := finallyProof{remaining: 256}
	if pBad.internalSwitchCoveredWithScopes(sw, covered) {
		t.Fatal("internalSwitchCoveredWithScopes accepted try-catch with uncovered handler EntryPC")
	}
}

func TestNodeRouteVisitedSmallLargeAndCyclic(t *testing.T) {
	target := &core.Node{Id: 99}
	missing := &core.Node{Id: 100}

	// 1. Small chain (<=16 routes) + 0-alloc fast path on Has.
	root := NewRootNodeRoute()
	root.Add(target)
	cur := root
	for i := 0; i < 6; i++ {
		cur = cur.NewChild(&core.Node{Id: i})
	}
	if found, ok := cur.Has(target); !ok || found != root {
		t.Fatalf("small chain Has(target): got (%v, %v)", found, ok)
	}
	if _, ok := cur.Has(missing); ok {
		t.Fatal("small chain Has(missing) unexpectedly true")
	}
	if !root.ChildrenHas(target) || root.ChildrenHas(missing) {
		t.Fatal("ChildrenHas mismatch on small chain")
	}
	if allocs := testing.AllocsPerRun(50, func() {
		if _, ok := cur.Has(target); !ok {
			t.Fatal("Has failed")
		}
	}); allocs != 0 {
		t.Fatalf("small chain NodeRoute.Has allocated %v times, want 0", allocs)
	}

	// 2. Large chain (>16 routes) promoting lazily to map + cycle safety.
	deep := root
	for i := 0; i < 24; i++ {
		deep = deep.NewChild(&core.Node{Id: 1000 + i})
	}
	// Introduce a cycle back to deep.
	root.AddParent(deep)
	if found, ok := deep.Has(target); !ok || found != root {
		t.Fatalf("large cyclic Has(target): got (%v, %v)", found, ok)
	}
	if _, ok := deep.Has(missing); ok {
		t.Fatal("large cyclic Has(missing) unexpectedly true")
	}
	if list := deep.getMapList(); len(list) != 25 {
		t.Fatalf("large cyclic getMapList len = %d, want 25", len(list))
	}
}
