package rewriter

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	"github.com/yaklang/javajive/internal/omap"
)

// TestLoopJmpRewriterWalksPastStructuredIfIntoDownstreamLoopExit verifies that
// an already-structured IfStatement inside a loop does not halt LoopJmpRewriter
// CFG traversal when it falls through to subsequent loop-dominated statements
// that exit to the loop's normal boundary.
func TestLoopJmpRewriterWalksPastStructuredIfIntoDownstreamLoopExit(t *testing.T) {
	root := core.NewNode(statements.NewMiddleStatement("start", nil))
	m := NewRootStatementManager(root)
	m.SetOriginalExceptionTable(nil)

	node := func(pc int, st statements.Statement) *core.Node {
		n := m.NewNode(st)
		n.OriginPC, n.HasOriginPC = pc, true
		return n
	}
	effect := func(pc int) *core.Node {
		return node(pc, statements.NewExpressionStatement(layerTestCall(pc)))
	}

	// Build a loop:
	//   do {
	//     if (outerCond) {
	//       if (firstCond) { e1(); } else { e2(); }   // already structured IfStatement
	//       if (secondCond) { e3(); } else { e4(); }  // already structured IfStatement exiting to loopEnd!
	//       // MUST receive `break;` to loopEnd!
	//     } else {
	//       if (backCond) continue; else { e5(); break; }
	//     }
	//   } while (true);
	//   loopEnd: after(); return;
	loopNode := m.NewNode(statements.NewDoWhileStatement(values.NewJavaLiteral(true, types.NewJavaPrimer(types.JavaBoolean)), nil))
	outerCond := node(10, &statements.ConditionStatement{Condition: values.NewJavaLiteral(true, types.NewJavaPrimer(types.JavaBoolean))})
	firstIf := node(20, statements.NewIfStatement(
		values.NewJavaLiteral(true, types.NewJavaPrimer(types.JavaBoolean)),
		[]statements.Statement{effect(21).Statement},
		[]statements.Statement{effect(22).Statement},
	))
	secondIf := node(30, statements.NewIfStatement(
		values.NewJavaLiteral(true, types.NewJavaPrimer(types.JavaBoolean)),
		[]statements.Statement{effect(31).Statement},
		[]statements.Statement{effect(32).Statement},
	))
	backCond := node(40, &statements.ConditionStatement{Condition: values.NewJavaLiteral(true, types.NewJavaPrimer(types.JavaBoolean))})
	elseExit := effect(50)
	loopEnd := effect(60)
	ret := node(70, statements.NewReturnStatement(nil))
	end := m.NewNode(statements.NewMiddleStatement("end", nil))

	root.AddNext(loopNode)
	loopNode.AddNext(outerCond)
	outerCond.AddNext(firstIf)
	outerCond.AddNext(backCond)
	firstIf.AddNext(secondIf)
	secondIf.AddNext(loopEnd)
	backCond.AddNext(loopNode)
	backCond.AddNext(elseExit)
	elseExit.AddNext(loopEnd)
	loopEnd.AddNext(ret)
	ret.AddNext(end)

	m.WhileNode = []*core.Node{loopNode}
	m.LoopRegionReducible = true
	m.refreshDominatorsShared()

	if err := LoopJmpRewriter(m, loopNode); err != nil {
		t.Fatalf("LoopJmpRewriter: %v", err)
	}
	if len(secondIf.Next) != 1 || !secondIf.Next[0].IsJmp {
		t.Fatalf("expected downstream structured if after firstIf to gain a break leaf, got Next=%v", secondIf.Next)
	}
	kind, label, ok := sourceTransferKind(secondIf.Next[0].Statement)
	if !ok || kind != "break" || label != "" {
		t.Fatalf("expected unlabeled break after downstream structured if, got kind=%q label=%q ok=%v", kind, label, ok)
	}
	if len(elseExit.Next) != 1 || !elseExit.Next[0].IsJmp {
		t.Fatalf("expected elseExit to also gain a break leaf, got Next=%v", elseExit.Next)
	}
}

// TestSwitchSharedTailDominatedDefaultAndDistinctOffsetBypassLabels verifies
// that when a switch has a common tail (mergeNode) reached by >=2 cases that
// flows into a switch-dominated default target (def), AND another explicit case
// at a different bytecode offset also bypasses the tail to def:
//  1. SwitchRewriter1 wraps switch + mergeNode in a labeled forwardRegion
//     exiting to def (even for a 1-node mergeNode tail).
//  2. Both distinct-offset bypassing labels (`default` and `case 0`) emit
//     `break LOOP_n;` instead of collapsing one label into an empty fall-through.
func TestSwitchSharedTailDominatedDefaultAndDistinctOffsetBypassLabels(t *testing.T) {
	root := core.NewNode(statements.NewMiddleStatement("start", nil))
	m := NewRootStatementManager(root)
	m.SetOriginalExceptionTable(nil)

	node := func(pc int, st statements.Statement) *core.Node {
		n := m.NewNode(st)
		n.OriginPC, n.HasOriginPC = pc, true
		return n
	}
	effect := func(pc int) *core.Node {
		return node(pc, statements.NewExpressionStatement(layerTestCall(pc)))
	}

	offsets := omap.NewEmptyOrderedMap[int, int32]()
	offsets.Set(0, 522)
	offsets.Set(1, 415)
	offsets.Set(2, 275)
	sw := node(246, statements.NewMiddleStatement(statements.MiddleSwitch, []any{
		nil,
		values.NewJavaLiteral(1, types.NewJavaPrimer(types.JavaInteger)),
		offsets,
		statements.SwitchDefault{Offset: 272},
	}))

	c2 := effect(275)
	c1 := effect(415)
	tail := effect(502) // single-node shared tail flowing directly to exit
	exit := effect(522) // switch-dominated post-tail continuation (shared by case 0 and default)
	ret := node(540, statements.NewReturnStatement(nil))
	end := m.NewNode(statements.NewMiddleStatement("end", nil))

	sw.SwitchCases = omap.NewEmptyOrderedMap[int, *core.Node]()
	sw.SwitchCases.Set(0, exit)
	sw.SwitchCases.Set(1, c1)
	sw.SwitchCases.Set(2, c2)
	sw.SwitchDefault = exit

	root.AddNext(sw)
	sw.AddNext(exit)
	sw.AddNext(c1)
	sw.AddNext(c2)
	c2.AddNext(tail)
	c1.AddNext(tail)
	tail.AddNext(exit)
	exit.AddNext(ret)
	ret.AddNext(end)

	if err := m.Rewrite(); err != nil {
		t.Fatalf("Rewrite: %v", err)
	}
	nodes, err := m.ToStatements(func(*core.Node) bool { return true })
	if err != nil {
		t.Fatalf("ToStatements: %v", err)
	}
	top := core.NodesToStatements(nodes)

	var block *statements.LabeledBlockStatement
	var countTail, countExit int
	var inspect func([]statements.Statement)
	inspect = func(body []statements.Statement) {
		for _, st := range body {
			if st == tail.Statement {
				countTail++
			}
			if st == exit.Statement {
				countExit++
			}
			if b, ok := st.(*statements.LabeledBlockStatement); ok {
				block = b
			}
			for _, child := range childStatementLists(st) {
				inspect(*child)
			}
		}
	}
	inspect(top)

	if block == nil || block.Label == "" || countTail != 1 || countExit != 1 {
		t.Fatalf("expected labeled block with single tail and single exit: block=%v tail=%d exit=%d", block, countTail, countExit)
	}
	if len(block.Body) != 2 || block.Body[1] != tail.Statement {
		t.Fatalf("expected labeled block body [switch, tail], got len=%d", len(block.Body))
	}
	swSt, ok := block.Body[0].(*statements.SwitchStatement)
	if !ok || len(swSt.Cases) != 4 {
		t.Fatalf("expected 4 switch arms (default, 2, 1, 0), got %T len=%d", block.Body[0], len(swSt.Cases))
	}
	for _, arm := range swSt.Cases {
		if len(arm.Body) == 0 {
			t.Fatalf("case %d (default=%t) has empty body and would fall through into shared tail", arm.IntValue, arm.IsDefault)
		}
		kind, label, ok := sourceTransferKind(arm.Body[len(arm.Body)-1])
		if !ok || kind != "break" {
			t.Fatalf("case %d (default=%t) must end with break, got kind=%q ok=%v", arm.IntValue, arm.IsDefault, kind, ok)
		}
		if arm.IsDefault || arm.IntValue == 0 {
			if label != block.Label {
				t.Fatalf("bypassing case %d (default=%t) must break %q, got %q", arm.IntValue, arm.IsDefault, block.Label, label)
			}
		} else {
			if label != "" {
				t.Fatalf("tail-entering case %d must use unlabeled break, got %q", arm.IntValue, label)
			}
		}
	}
}
