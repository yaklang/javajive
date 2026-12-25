package rewriter

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	"github.com/yaklang/javajive/internal/omap"
)

func TestLongtailR19SwitchJumpOnlyDefaultPromotesEmptyMerge(t *testing.T) {
	for _, tc := range []struct {
		name            string
		jumpOnlyDefault bool
		sharedNonJump   bool
		wantEmptyMerge  bool
	}{
		{name: "jump_only_default_promotes_merge", jumpOnlyDefault: true, sharedNonJump: false, wantEmptyMerge: true},
		{name: "real_default_body_not_promoted", jumpOnlyDefault: false, sharedNonJump: false, wantEmptyMerge: false},
		{name: "shared_non_jump_explicit_case_blocks_promotion", jumpOnlyDefault: true, sharedNonJump: true, wantEmptyMerge: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Duff's-device fall-through switch:
			//   case 2 -> body2 -> case 1 -> body1 -> merge -> ret
			//   default -> merge (originally OP_GOTO stub, recorded in SwitchJumpOnlyDefault)
			// Only 1 case body (body1) exits to merge (c == 1).
			root := jumpTestNode("root")
			key := values.NewJavaLiteral(1, types.NewJavaPrimer(types.JavaInteger))
			sw := core.NewNode(&statements.MiddleStatement{Flag: "switch", Data: []any{omap.NewEmptyOrderedMap[int, int](), key}})
			body2 := jumpTestNode("step2()")
			body1 := jumpTestNode("step1()")
			merge := jumpTestNode("afterSwitch()")
			ret := core.NewNode(&statements.ReturnStatement{})
			end := core.NewNode(&statements.MiddleStatement{Flag: "end"})

			sw.SwitchCases = omap.NewEmptyOrderedMap[int, *core.Node]()
			sw.SwitchCases.Set(2, body2)
			sw.SwitchCases.Set(1, body1)
			if tc.sharedNonJump {
				sw.SwitchCases.Set(3, merge)
			}
			sw.SwitchDefault = merge
			sw.SwitchJumpOnlyDefault = tc.jumpOnlyDefault

			root.AddNext(sw)
			sw.AddNext(body2)
			sw.AddNext(body1)
			sw.AddNext(merge)
			body2.AddNext(body1)
			body1.AddNext(merge)
			merge.AddNext(ret)
			ret.AddNext(end)

			manager := NewRootStatementManager(root)
			manager.DominatorMap = GenerateDominatorTree(root)

			if err := SwitchRewriter1(manager, sw); err != nil {
				t.Fatalf("SwitchRewriter1: %v", err)
			}
			if sw.SwitchEmptyDefaultMerge != tc.wantEmptyMerge {
				t.Fatalf("SwitchEmptyDefaultMerge = %v, want %v", sw.SwitchEmptyDefaultMerge, tc.wantEmptyMerge)
			}
			if sw.SwitchHasProvedMerge != tc.wantEmptyMerge {
				t.Fatalf("SwitchHasProvedMerge = %v, want %v", sw.SwitchHasProvedMerge, tc.wantEmptyMerge)
			}
		})
	}
}

func TestLongtailR19ForwardRegionSearchesOuterDominatorAncestors(t *testing.T) {
	// 3-level fall-through conditional ladder:
	//   if (rem != 1) {
	//       if (rem != 2) {
	//           if (rem != 3) { break LOOP_1; } else { step2(); }
	//       }
	//       step1();
	//   }
	//   step0();
	//   exit();
	// cond117's immediate enclosing ConditionStatement dominator (cond107) does
	// NOT form a closed forward region to exit because cond107 -> step1 -> step0
	// leaves cond107. materializeForwardRegionExits must walk past cond107 to
	// outer ancestor cond100 (which IS closed to exit) and seal cond117 -> exit
	// BEFORE cond117 is structured.
	truth := values.NewJavaLiteral(true, types.NewJavaPrimer(types.JavaBoolean))
	mkCond := func(id, pc int) *core.Node {
		n := core.NewNode(&statements.ConditionStatement{Condition: truth})
		n.Id, n.OriginPC, n.HasOriginPC = id, pc, true
		n.TrueNode = func() *core.Node { return n.Next[0] }
		n.FalseNode = func() *core.Node { return n.Next[1] }
		return n
	}
	mkStmt := func(id, pc int) *core.Node {
		n := core.NewNode(statements.NewExpressionStatement(values.NewJavaLiteral(id, types.NewJavaPrimer(types.JavaInteger))))
		n.Id, n.OriginPC, n.HasOriginPC = id, pc, true
		return n
	}
	root := core.NewNode(&statements.MiddleStatement{Flag: "start"})
	root.Id, root.OriginPC, root.HasOriginPC = 0, 0, true
	cond100 := mkCond(1, 100)
	cond107 := mkCond(2, 107)
	cond117 := mkCond(3, 117)
	step2 := mkStmt(4, 148)
	step1 := mkStmt(5, 159)
	step0 := mkStmt(6, 191)
	exit := mkStmt(7, 217)
	ret := core.NewNode(&statements.ReturnStatement{})
	ret.Id, ret.OriginPC, ret.HasOriginPC = 8, 230, true

	root.AddNext(cond100)
	cond100.AddNext(cond107)
	cond100.AddNext(step0)
	cond107.AddNext(cond117)
	cond107.AddNext(step1)
	cond117.AddNext(step2)
	cond117.AddNext(exit)
	step2.AddNext(step1)
	step1.AddNext(step0)
	step0.AddNext(exit)
	exit.AddNext(ret)

	m := NewRootStatementManager(root)
	m.SetOriginalExceptionTable(nil)
	m.currentNodeId = 100
	m.IfNodes = []*core.Node{cond100, cond107, cond117}
	m.DominatorMap = GenerateDominatorTree(root)

	materializeForwardRegionExits(m, cond117)
	region := m.primaryForwardRegion(cond100)
	if region == nil || region.exit != exit {
		t.Fatalf("expected cond100 to own closed forward region to exit, got %+v", region)
	}
	jump := cond117.Next[1]
	tr, ok := jump.Statement.(*statements.CustomStatement)
	if !ok {
		t.Fatalf("expected cond117 false branch to be sealed as break jump, got %T", jump.Statement)
	}
	kind, label, ok := tr.SourceTransferProtocol()
	if !ok || kind != "break" || label != region.label {
		t.Fatalf("expected break %s on cond117 false branch, got kind=%q label=%q ok=%v", region.label, kind, label, ok)
	}

	// Structure innermost-to-outermost and verify clean single-exit labeled block.
	if err := IfRewriter(m, cond117); err != nil {
		t.Fatalf("IfRewriter(cond117): %v", err)
	}
	m.refreshDominatorsShared()
	if err := IfRewriter(m, cond107); err != nil {
		t.Fatalf("IfRewriter(cond107): %v", err)
	}
	m.refreshDominatorsShared()
	if err := IfRewriter(m, cond100); err != nil {
		t.Fatalf("IfRewriter(cond100): %v", err)
	}
	wrapper := root.Next[0]
	lbl, ok := wrapper.Statement.(*statements.LabeledBlockStatement)
	if !ok || lbl.Label != region.label {
		t.Fatalf("expected outer LabeledBlockStatement %q, got %T", region.label, wrapper.Statement)
	}
	if len(wrapper.Next) != 1 || wrapper.Next[0] != exit {
		t.Fatalf("expected sole continuation exit, got %d nexts", len(wrapper.Next))
	}
}

func TestLongtailR19ForwardRegionRefusesSealingMultiExitStructuredNode(t *testing.T) {
	// Defense-in-depth: if an already-structured IfStatement still carries two
	// non-encoded normal exits [work, exit], materializeForwardRegionExits must
	// refuse to attach a post-statement break onto one of those exits.
	truth := values.NewJavaLiteral(true, types.NewJavaPrimer(types.JavaBoolean))
	root := core.NewNode(&statements.MiddleStatement{Flag: "start"})
	owner := core.NewNode(&statements.ConditionStatement{Condition: truth})
	cond := core.NewNode(&statements.ConditionStatement{Condition: truth})
	innerIf := core.NewNode(statements.NewIfStatement(truth, []statements.Statement{statements.NewExpressionStatement(truth)}, nil))
	work := core.NewNode(statements.NewExpressionStatement(truth))
	exit := core.NewNode(statements.NewExpressionStatement(truth))
	ret := core.NewNode(&statements.ReturnStatement{})
	for i, n := range []*core.Node{root, owner, cond, innerIf, work, exit, ret} {
		n.Id, n.OriginPC, n.HasOriginPC = i, 10*i, true
	}
	owner.TrueNode = func() *core.Node { return owner.Next[0] }
	owner.FalseNode = func() *core.Node { return owner.Next[1] }
	cond.TrueNode = func() *core.Node { return cond.Next[0] }
	cond.FalseNode = func() *core.Node { return cond.Next[1] }

	root.AddNext(owner)
	owner.AddNext(cond)
	owner.AddNext(work)
	cond.AddNext(innerIf)
	cond.AddNext(work)
	innerIf.AddNext(work)
	innerIf.AddNext(exit)
	work.AddNext(exit)
	exit.AddNext(ret)

	m := NewRootStatementManager(root)
	m.SetOriginalExceptionTable(nil)
	m.currentNodeId = 100
	m.DominatorMap = GenerateDominatorTree(root)

	materializeForwardRegionExits(m, cond)
	if len(innerIf.Next) != 2 || innerIf.Next[0] != work || innerIf.Next[1] != exit {
		t.Fatalf("multi-exit structured IfStatement must not have one exit replaced by a post-statement break, got %d nexts", len(innerIf.Next))
	}
}

func TestLongtailR19DominateIndexVersionGuardAndReducibleCFG(t *testing.T) {
	// Verify currentDominateIndex rebuilds after direct DominatorMap replacement
	// (when domMapVersion == 0) instead of returning stale Euler intervals.
	root := jumpTestNode("root")
	a := jumpTestNode("a")
	b := jumpTestNode("b")
	root.AddNext(a)
	a.AddNext(b)

	m := NewRootStatementManager(root)
	m.DominatorMap = GenerateDominatorTree(root)
	if !m.ownsNode(a, b) {
		t.Fatal("expected a to dominate b before graph change")
	}

	// Reassign DominatorMap directly (simulating manual test mutation) so a no longer dominates b.
	root.AddNext(b)
	m.DominatorMap = GenerateDominatorTree(root)
	if m.ownsNode(a, b) {
		t.Fatal("ownsNode returned stale cached dominance after direct DominatorMap replacement")
	}

	// Verify isReducibleCFG using DominateIndex distinguishes reducible vs irreducible loops.
	rEntry := jumpTestNode("entry")
	rHead := jumpTestNode("head")
	rBody := jumpTestNode("body")
	rEntry.AddNext(rHead)
	rHead.AddNext(rBody)
	rBody.AddNext(rHead)
	if !isReducibleCFG(rEntry, GenerateDominatorTree(rEntry)) {
		t.Fatal("single-entry natural loop must be reducible")
	}

	irrEntry := jumpTestNode("entry")
	irrA := jumpTestNode("A")
	irrB := jumpTestNode("B")
	irrEntry.AddNext(irrA)
	irrEntry.AddNext(irrB)
	irrA.AddNext(irrB)
	irrB.AddNext(irrA)
	if isReducibleCFG(irrEntry, GenerateDominatorTree(irrEntry)) {
		t.Fatal("two-entry mutual cycle must be irreducible")
	}
}
