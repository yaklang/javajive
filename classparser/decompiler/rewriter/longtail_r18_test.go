package rewriter

import (
	"slices"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestLongtailR18ArmTailSharedVoidReturnSplitAndPreserved(t *testing.T) {
	// Nested conditional shape:
	//   root -> condA
	//   condA (true) -> condB, (false) -> nextBlock
	//   condB (true) -> effect -> sharedRet, (false) -> nextBlock
	//   nextBlock -> sharedRet
	//   sharedRet: return;
	// Without arm-tail shared terminal splitting, `effect -> sharedRet` was
	// not cloned into condB's true arm and later dropped by IfRewriter,
	// silently falling through from `effect` into `nextBlock`.
	boolean := values.NewJavaLiteral(true, types.NewJavaPrimer(types.JavaBoolean))
	root := jumpTestNode("root")
	condA := core.NewNode(&statements.ConditionStatement{Condition: boolean})
	condB := core.NewNode(&statements.ConditionStatement{Condition: boolean})
	effect := jumpTestNode("effect()")
	nextBlock := jumpTestNode("nextBlock()")
	sharedRet := core.NewNode(&statements.ReturnStatement{})
	end := core.NewNode(&statements.MiddleStatement{Flag: "end"})

	root.AddNext(condA)
	condA.AddNext(condB)
	condA.AddNext(nextBlock)
	condB.AddNext(effect)
	condB.AddNext(nextBlock)
	effect.AddNext(sharedRet)
	nextBlock.AddNext(sharedRet)
	sharedRet.AddNext(end)

	manager := NewRootStatementManager(root)
	manager.DominatorMap = GenerateDominatorTree(root)

	if err := IfRewriter(manager, condB); err != nil {
		t.Fatalf("IfRewriter(condB): %v", err)
	}
	ifB := condA.Next[0]
	ifBSt, ok := ifB.Statement.(*statements.IfStatement)
	if !ok {
		t.Fatalf("expected IfStatement for condB, got %T", ifB.Statement)
	}
	if len(ifBSt.IfBody) != 2 {
		t.Fatalf("expected [effect(), return;] in condB IfBody, got %d statements", len(ifBSt.IfBody))
	}
	if _, ok := ifBSt.IfBody[1].(*statements.ReturnStatement); !ok {
		t.Fatalf("expected trailing ReturnStatement in condB IfBody, got %T", ifBSt.IfBody[1])
	}
	if len(ifBSt.ElseBody) != 0 {
		t.Fatalf("expected empty ElseBody for condB, got %d statements", len(ifBSt.ElseBody))
	}
	if len(ifB.Next) != 1 || ifB.Next[0] != nextBlock {
		t.Fatalf("expected condB sole continuation nextBlock, got %d successors", len(ifB.Next))
	}

	manager.refreshDominatorsShared()
	if err := IfRewriter(manager, condA); err != nil {
		t.Fatalf("IfRewriter(condA): %v", err)
	}
	ifA := root.Next[0]
	ifASt, ok := ifA.Statement.(*statements.IfStatement)
	if !ok {
		t.Fatalf("expected IfStatement for condA, got %T", ifA.Statement)
	}
	if len(ifASt.ElseBody) != 0 {
		t.Fatalf("condA must not capture shared merge target nextBlock into ElseBody (got %d)", len(ifASt.ElseBody))
	}
	if len(ifA.Next) != 1 || ifA.Next[0] != nextBlock {
		t.Fatalf("expected condA continuation nextBlock, got %v", ifA.Next)
	}
}

func TestLongtailR18UnsplitTerminatorFailsClosedAndMergeNotCapturedAsElse(t *testing.T) {
	// If a shared value-returning terminal leaf cannot be safely split (here:
	// opaque non-copy-stable expression with missing origin PC), IfRewriter
	// must NOT silently drop the un-emitted return edge, and an enclosing
	// condition that dominates a merge continuation reached from its true arm
	// must NOT capture that merge continuation into ElseBody.
	boolean := values.NewJavaLiteral(true, types.NewJavaPrimer(types.JavaBoolean))
	root := jumpTestNode("root")
	condOuter := core.NewNode(&statements.ConditionStatement{Condition: boolean})
	innerIf := core.NewNode(statements.NewIfStatement(boolean, []statements.Statement{jumpTestNode("inner()").Statement}, nil))
	mergeNode := jumpTestNode("merge()")
	opaqueVal := values.NewCustomValue(func(*class_context.ClassContext) string { return "opaque()" }, func() types.JavaType { return types.NewJavaPrimer(types.JavaInteger) })
	unsplitRet := core.NewNode(&statements.ReturnStatement{JavaValue: opaqueVal})
	end := core.NewNode(&statements.MiddleStatement{Flag: "end"})

	root.AddNext(condOuter)
	condOuter.AddNext(innerIf)
	condOuter.AddNext(mergeNode)
	innerIf.AddNext(mergeNode)
	innerIf.AddNext(unsplitRet)
	mergeNode.AddNext(unsplitRet)
	unsplitRet.AddNext(end)

	manager := NewRootStatementManager(root)
	manager.DominatorMap = GenerateDominatorTree(root)

	if err := IfRewriter(manager, condOuter); err != nil {
		t.Fatalf("IfRewriter(condOuter): %v", err)
	}
	ifNode := root.Next[0]
	ifSt, ok := ifNode.Statement.(*statements.IfStatement)
	if !ok {
		t.Fatalf("expected IfStatement, got %T", ifNode.Statement)
	}
	if len(ifSt.ElseBody) != 0 {
		t.Fatalf("mergeNode reached from IfBody must not be captured into ElseBody, got %d statements", len(ifSt.ElseBody))
	}
	if !slices.Contains(ifNode.Next, unsplitRet) || !slices.Contains(ifNode.Next, mergeNode) {
		t.Fatalf("expected both mergeNode and unsplitRet retained on IfStatement.Next so ToStatements fails closed, got %d nexts", len(ifNode.Next))
	}
}

func TestLongtailR18SingleExitOppositeArmSkipsRedundantReturnSplit(t *testing.T) {
	// When the opposite arm already terminates unconditionally at EndNode
	// (`if (c) { return 30; } else { assign(); } return r;`), splitting
	// `assign() -> sharedRet` is unnecessary and would break fall-through
	// else-if chain preservation.
	boolean := values.NewJavaLiteral(true, types.NewJavaPrimer(types.JavaBoolean))
	root := jumpTestNode("root")
	ext := jumpTestNode("ext")
	cond := core.NewNode(&statements.ConditionStatement{Condition: boolean})
	earlyRet := core.NewNode(&statements.ReturnStatement{JavaValue: values.NewJavaLiteral(30, types.NewJavaPrimer(types.JavaInteger))})
	assign := jumpTestNode("r = 40")
	sharedRet := core.NewNode(&statements.ReturnStatement{})
	end := core.NewNode(&statements.MiddleStatement{Flag: "end"})

	root.AddNext(cond)
	root.AddNext(ext)
	cond.AddNext(earlyRet)
	cond.AddNext(assign)
	earlyRet.AddNext(end)
	assign.AddNext(sharedRet)
	ext.AddNext(sharedRet)
	sharedRet.AddNext(end)

	manager := NewRootStatementManager(root)
	manager.DominatorMap = GenerateDominatorTree(root)

	splitSharedTerminalLeaves(manager, cond)
	if len(assign.Next) != 1 || assign.Next[0] != sharedRet {
		t.Fatal("unexpected split of arm-tail return when opposite arm already terminates at EndNode")
	}
}
