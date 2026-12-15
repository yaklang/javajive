package rewriter

import (
	"slices"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

// TestPropagateHiddenNextPreservesSwitchBreakInLoopBody verifies that
// IfRewriter propagates absorbed HideNext jump targets (such as a switch break
// leaf returning to the switch merge inside an enclosing loop) onto the
// resulting IfStatement node, and that loopAnalysisSuccessors includes HideNext
// and ExtraHideNext even when normal Next edges are present so enclosing-loop
// body discovery keeps the switch arm inside the loop.
func TestPropagateHiddenNextPreservesSwitchBreakInLoopBody(t *testing.T) {
	boolean := values.NewJavaLiteral(true, types.NewJavaPrimer(types.JavaBoolean))

	// Model a loop header -> switch -> case with `if (cond) return; else break(HideNext=switchMerge)` -> switchMerge -> loopHeader.
	root := jumpTestNode("root")
	loopHeader := jumpTestNode("loopHeader")
	switchDispatch := jumpTestNode("switchDispatch")
	caseIf := core.NewNode(&statements.ConditionStatement{Condition: boolean})
	retLeaf := core.NewNode(&statements.ReturnStatement{})
	breakLeaf := jumpTestNode("break")
	breakLeaf.IsJmp = true
	switchMerge := jumpTestNode("switchMerge")
	otherCase := jumpTestNode("otherCase")
	loopExit := core.NewNode(&statements.ReturnStatement{})

	root.AddNext(loopHeader)
	loopHeader.AddNext(switchDispatch)
	loopHeader.AddNext(loopExit)

	switchDispatch.AddNext(caseIf)
	switchDispatch.AddNext(otherCase)
	otherCase.AddNext(switchMerge)

	caseIf.AddNext(retLeaf)
	caseIf.AddNext(breakLeaf)
	// SwitchRewriter converts the case break edge into HideNext=switchMerge and removes the normal edge.
	breakLeaf.HideNext = switchMerge

	switchMerge.AddNext(loopHeader)

	manager := NewRootStatementManager(root)
	manager.DominatorMap = GenerateDominatorTree(root)
	if err := IfRewriter(manager, caseIf); err != nil {
		t.Fatalf("IfRewriter: %v", err)
	}

	var rewrittenIf *core.Node
	for _, n := range switchDispatch.Next {
		if _, ok := n.Statement.(*statements.IfStatement); ok {
			rewrittenIf = n
			break
		}
	}
	if rewrittenIf == nil {
		t.Fatal("expected rewritten IfStatement node under switchDispatch")
	}
	if rewrittenIf.HideNext != nil {
		t.Fatalf("IfRewriter must not mutate leaf-only HideNext on structured container: got %v", rewrittenIf.HideNext)
	}
	if !slices.Contains(rewrittenIf.ExtraHideNext, switchMerge) {
		t.Fatalf("IfRewriter dropped HideNext target switchMerge: ExtraHideNext=%v", rewrittenIf.ExtraHideNext)
	}

	// Even if an enclosing container also has normal Next edges plus multiple hidden targets,
	// loopReachabilitySuccessors must expose all of them without duplicates, while
	// loopAnalysisSuccessors keeps only normal Next so absorbed breaks are not treated as
	// direct rewritable loop exits.
	altTarget := jumpTestNode("altTarget")
	extraTarget := jumpTestNode("extraTarget")
	container := jumpTestNode("container")
	container.AddNext(altTarget)
	container.HideNext = switchMerge
	container.ExtraHideNext = []*core.Node{extraTarget, switchMerge}

	reachSuccs := loopReachabilitySuccessors(container)
	if !slices.Contains(reachSuccs, altTarget) || !slices.Contains(reachSuccs, switchMerge) || !slices.Contains(reachSuccs, extraTarget) {
		t.Fatalf("loopReachabilitySuccessors missed hidden targets: got %v", reachSuccs)
	}
	if len(reachSuccs) != 3 {
		t.Fatalf("loopReachabilitySuccessors returned duplicates: len=%d", len(reachSuccs))
	}
	exitSuccs := loopAnalysisSuccessors(container)
	if len(exitSuccs) != 1 || exitSuccs[0] != altTarget {
		t.Fatalf("loopAnalysisSuccessors must not leak ExtraHideNext into loop exit search: got %v", exitSuccs)
	}

	// Verify enclosing loop body discovery sees rewrittenIf as part of the loop body via ExtraHideNext -> switchMerge -> loopHeader.
	domTree := GenerateDominatorTree(root)
	body := circleBaseBodyInto(switchMerge, loopHeader, domTree, false, nil)
	if !body.Has(rewrittenIf) {
		t.Fatal("enclosing loop body lost switch-case IfStatement whose only path back to loopHeader is via ExtraHideNext")
	}
}
