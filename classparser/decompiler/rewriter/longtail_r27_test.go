package rewriter

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/utils"
)

func TestLongtailR27CSRCircleBaseBodyAndLazyProtectedAugment(t *testing.T) {
	// Build a reducible loop CFG with:
	//   entry -> header -> {bodyA, exitNode}
	//   bodyA -> bodyB (via HideNext) and bodyC (via ExtraHideNext)
	//   bodyB -> header (back-edge)
	//   bodyC -> bodyB
	//   exitNode -> afterExit (outside loop)
	entry := core.NewNode(statements.NewMiddleStatement("entry", nil))
	entry.Id = 1
	header := core.NewNode(statements.NewMiddleStatement("header", nil))
	header.Id = 2
	bodyA := core.NewNode(statements.NewMiddleStatement("bodyA", nil))
	bodyA.Id = 3
	bodyB := core.NewNode(statements.NewMiddleStatement("bodyB", nil))
	bodyB.Id = 4
	bodyC := core.NewNode(statements.NewMiddleStatement("bodyC", nil))
	bodyC.Id = 5
	exitNode := core.NewNode(statements.NewMiddleStatement("exit", nil))
	exitNode.Id = 6
	afterExit := core.NewNode(statements.NewMiddleStatement("afterExit", nil))
	afterExit.Id = 7

	entry.AddNext(header)
	header.AddNext(bodyA)
	header.AddNext(exitNode)
	bodyA.HideNext = bodyB
	bodyA.ExtraHideNext = []*core.Node{bodyC}
	bodyC.AddNext(bodyB)
	bodyB.AddNext(header)
	exitNode.AddNext(afterExit)

	domTree := map[*core.Node][]*core.Node{
		entry:    {header},
		header:   {bodyA, exitNode},
		bodyA:    {bodyB, bodyC},
		exitNode: {afterExit},
	}
	domIdx := utils.NewDominateIndex(domTree)
	scratch := &loopElementScratch{}

	// Run twice reusing the same scratch buffers to verify zero stale CSR state.
	for round := 0; round < 2; round++ {
		body := circleBaseBodyWithDomInto(header, header, domTree, domIdx, true, scratch)
		if body.Len() != 4 || !body.Has(header) || !body.Has(bodyA) || !body.Has(bodyB) || !body.Has(bodyC) {
			t.Fatalf("round %d: expected exact 4-node loop body {header, bodyA, bodyB, bodyC}, len=%d", round, body.Len())
		}
		if body.Has(entry) || body.Has(exitNode) || body.Has(afterExit) {
			t.Fatalf("round %d: loop body leaked pre-header or exit nodes", round)
		}
	}

	// Verify slice-free Clone isolation and lazy copy-on-write in augmentCircleBodyWithNodes:
	// when a MiddleTryStart candidate inside the loop body requires no retry augmentation,
	// augmentCircleBodyWithNodes must return the exact `base` pointer without allocating a clone.
	tryCandidate := core.NewNode(statements.NewMiddleStatement("try", nil))
	tryCandidate.Id = 8
	tryCandidate.HasProtectedRange = true
	base := circleBaseBodyWithDomInto(header, header, domTree, domIdx, true, scratch)
	cloned := base.Clone()
	cloned.Add(tryCandidate)
	if base.Has(tryCandidate) {
		t.Fatal("Set.Clone mutated original base set")
	}
	augmented := augmentCircleBodyWithNodes(cloned, header, []*core.Node{tryCandidate})
	if augmented != cloned {
		t.Fatal("augmentCircleBodyWithNodes allocated an eager clone even though no protected-retry node was added")
	}
}
