package rewriter

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func splitSlotTryFinallyFixture(storeASlot int) (*statements.TryCatchStatement, *values.JavaRef, *values.JavaRef, *statements.AssignStatement, *statements.AssignStatement) {
	strHashType := types.NewJavaClass("demo.StringHash")
	throwableType := types.NewJavaClass("java.lang.Throwable")
	boolType := types.NewJavaPrimer(types.JavaBoolean)

	outer := values.NewJavaRef(utils.NewRootVariableId(), values.JavaNull, strHashType.Copy())
	outer.MarkOriginalLocalDeclaration(1, 0, values.JavaNull)

	inner := values.NewJavaRef(utils.NewRootVariableId(), nil, strHashType.Copy())
	cond := values.NewJavaRef(utils.NewRootVariableId(), nil, boolType)

	instA := &values.JavaClassMember{Name: "demo.HashA", Member: "INSTANCE", Description: "Ldemo/StringHash;", JavaType: strHashType.Copy(), OriginPC: 53, HasOriginPC: true}
	instB := &values.JavaClassMember{Name: "demo.HashB", Member: "INSTANCE", Description: "Ldemo/StringHash;", JavaType: strHashType.Copy(), OriginPC: 74, HasOriginPC: true}
	targetField := &values.JavaClassMember{Name: "demo.Util", Member: "VALID", Description: "Ldemo/StringHash;", JavaType: strHashType.Copy()}

	declInner := statements.NewAssignStatement(inner, nil, false)
	declInner.IsDeclare = true

	storeA := statements.NewAssignStatement(inner, instA, false)
	storeA.OriginPC, storeA.HasOriginPC = 56, true
	storeA.MarkOriginalLocalStore(56, storeASlot)

	storeB := statements.NewAssignStatement(inner, instB, false)
	storeB.OriginPC, storeB.HasOriginPC = 77, true
	storeB.MarkOriginalLocalStore(77, 0)

	branch := statements.NewIfStatement(cond, []statements.Statement{storeA}, []statements.Statement{storeB})

	makeCleanup := func(ref *values.JavaRef, pc0, pc1, pc2 int) *statements.IfStatement {
		instUnknown := &values.JavaClassMember{Name: "demo.UnknownHash", Member: "INSTANCE", Description: "Ldemo/StringHash;", JavaType: strHashType.Copy(), OriginPC: pc0, HasOriginPC: true}
		assignUnknown := statements.NewAssignStatement(targetField, instUnknown, false)
		assignUnknown.OriginPC, assignUnknown.HasOriginPC = pc1, true
		assignVal := statements.NewAssignStatement(targetField, ref, false)
		assignVal.OriginPC, assignVal.HasOriginPC = pc2, true
		eqNull := &values.JavaExpression{Op: values.EQ, Values: []values.JavaValue{values.JavaNull, ref}, Typ: boolType}
		return statements.NewIfStatement(eqNull, []statements.Statement{assignUnknown}, []statements.Statement{assignVal})
	}

	normalCleanup := makeCleanup(inner, 83, 86, 93)
	catchCleanup := makeCleanup(outer, 105, 108, 115)
	finallyCleanup := makeCleanup(outer, 127, 130, 137)

	exCatch := values.NewJavaRef(utils.NewRootVariableId(), nil, throwableType.Copy())
	exFinally := values.NewJavaRef(utils.NewRootVariableId(), nil, throwableType.Copy())
	rethrow := statements.NewThrowStatement(exFinally)
	rethrow.OriginPC, rethrow.HasOriginPC = 141, true

	tr := &statements.TryCatchStatement{
		TryBody:   []statements.Statement{declInner, branch, normalCleanup},
		Exception: []*values.JavaRef{exCatch, exFinally},
		Handlers: []statements.CatchHandler{
			{EntryPC: 99, CatchAll: false, ProtectedRanges: [][2]int{{2, 78}}},
			{EntryPC: 121, CatchAll: true, ProtectedRanges: [][2]int{{2, 78}}},
		},
		CatchBodies: [][]statements.Statement{
			{catchCleanup},
			{finallyCleanup, rethrow},
		},
	}
	return tr, outer, inner, storeA, storeB
}

func TestLongtailR24EmptyCatchAndSplitSlotFinally(t *testing.T) {
	t.Run("valid empty catch with multi-branch split-slot tail stores", func(t *testing.T) {
		tr, outer, inner, storeA, _ := splitSlotTryFinallyFixture(0)
		region, ok := RecoverCatchAllFinallyForSource(tr)
		if !ok {
			t.Fatal("expected RecoverCatchAllFinallyForSource to recover try/empty-catch/finally with split-slot local")
		}
		if len(region.Exceptions) != 1 || len(region.CatchBodies) != 1 || len(region.CatchBodies[0]) != 0 {
			t.Fatalf("expected 1 empty catch body, got exceptions=%d catchBodies=%d len0=%d", len(region.Exceptions), len(region.CatchBodies), len(region.CatchBodies[0]))
		}
		if len(region.Cleanup) != 1 || len(region.TryBody) != 1 {
			t.Fatalf("expected 1 cleanup statement and 1 try body statement (branch only), got cleanup=%d tryBody=%d", len(region.Cleanup), len(region.TryBody))
		}
		// Canonical AST must remain completely unmutated.
		if storeA.LeftValue != inner {
			t.Fatal("canonical storeA.LeftValue was mutated")
		}
		if rewrittenBranch, ok := region.TryBody[0].(*statements.IfStatement); !ok {
			t.Fatalf("expected rewritten IfStatement in TryBody, got %T", region.TryBody[0])
		} else if st, ok := rewrittenBranch.IfBody[0].(*statements.AssignStatement); !ok || st.LeftValue != outer {
			t.Fatalf("expected rebound assignment target to outer ref, got %#v", rewrittenBranch.IfBody[0])
		}
	})

	t.Run("rejects unprotected non-empty catch body", func(t *testing.T) {
		tr, _, _, _, _ := splitSlotTryFinallyFixture(0)
		extra := statements.NewAssignStatement(
			&values.JavaClassMember{Name: "demo.Util", Member: "SIDE", Description: "I", JavaType: types.NewJavaPrimer(types.JavaInteger)},
			values.NewJavaLiteral(1, types.NewJavaPrimer(types.JavaInteger)),
			false,
		)
		extra.OriginPC, extra.HasOriginPC = 99, true
		tr.CatchBodies[0] = append([]statements.Statement{extra}, tr.CatchBodies[0]...)
		if _, ok := RecoverCatchAllFinallyForSource(tr); ok {
			t.Fatal("expected non-empty unprotected catch body to fail closed")
		}
	})

	t.Run("rejects unprotected catch covering outside catch-all range", func(t *testing.T) {
		tr, _, _, _, _ := splitSlotTryFinallyFixture(0)
		tr.Handlers[0].ProtectedRanges = [][2]int{{1, 78}}
		if _, ok := RecoverCatchAllFinallyForSource(tr); ok {
			t.Fatal("expected catch handler with range outside catch-all to fail closed")
		}
	})

	t.Run("rejects non-tail store to split inner local", func(t *testing.T) {
		tr, _, _, _, _ := splitSlotTryFinallyFixture(0)
		afterStore := statements.NewExpressionStatement(&values.FunctionCallExpression{
			ClassName: "demo.Side", FunctionName: "boom", Descriptor: "()V", IsStatic: true, OriginPC: 70, HasOriginPC: true,
		})
		br := tr.TryBody[1].(*statements.IfStatement)
		br.IfBody = append(br.IfBody, afterStore)
		if _, ok := RecoverCatchAllFinallyForSource(tr); ok {
			t.Fatal("expected non-tail store before throwing statement to fail closed")
		}
	})

	t.Run("rejects mismatched physical slot witness", func(t *testing.T) {
		tr, _, _, _, _ := splitSlotTryFinallyFixture(3) // slot 3 != outer slot 0
		if _, ok := RecoverCatchAllFinallyForSource(tr); ok {
			t.Fatal("expected mismatched physical slot witness to fail closed")
		}
	})
}

func TestLongtailR24SealLoopSkipsDominatedInternalEdge(t *testing.T) {
	root := &core.Node{Id: 1, Statement: &statements.CustomStatement{Name: "root"}}
	loop := &core.Node{Id: 2, Statement: &statements.DoWhileStatement{}}
	bodyA := &core.Node{Id: 3, Statement: &statements.CustomStatement{Name: "a"}, HasOriginPC: true, OriginPC: 10}
	bodyB := &core.Node{Id: 4, Statement: &statements.CustomStatement{Name: "b"}, HasOriginPC: true, OriginPC: 20}
	loopEnd := &core.Node{Id: 5, Statement: &statements.CustomStatement{Name: "end"}, HasOriginPC: true, OriginPC: 30}

	root.AddNext(loop)
	loop.AddNext(bodyA)
	bodyA.AddNext(bodyB)
	bodyB.AddNext(loop)
	bodyB.AddNext(loopEnd)

	m := &RewriteManager{
		RootNode:              root,
		LoopRegionReducible:   true,
		originalHandlersKnown: true,
		domMapDirty:           true,
	}
	m.refreshDominatorsShared()
	beforeVersion := m.domMapVersion
	// Force domMapDirty so any refreshDominatorsShared() call would bump domMapVersion.
	m.domMapDirty = true

	// bodyA -> bodyB is an internal loop edge where loop dominates bodyB.
	// sealLoopForwardRegionExit must reject in O(1) without refreshing dominators.
	if sealLoopForwardRegionExit(m, loop, loopEnd, bodyA, bodyB) {
		t.Fatal("expected internal loop edge to be rejected")
	}
	if m.domMapVersion != beforeVersion {
		t.Fatalf("domMapVersion changed from %d to %d: expected O(1) ownsNode skip before refreshDominatorsShared", beforeVersion, m.domMapVersion)
	}
}
