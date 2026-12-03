package rewriter

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
)

// A node that strictly dominates a loop header lies on every entry path to it,
// so it cannot belong to that loop's body (dominance is antisymmetric). An inner
// loop whose only exits are `continue OUTER` and `return` makes the enclosing
// loop header reachable from the inner body; the unrestricted reverse search
// used to seed from the pre-header and swallow the outer header, which then
// lost its back edge and collapsed to an empty loop.
func TestLoopBodyNeverAbsorbsStrictDominators(t *testing.T) {
	root := core.NewNode(&statements.ConditionStatement{})
	outer := core.NewNode(statements.NewDoWhileStatement(nil, nil))
	preheader := core.NewNode(statements.NewDoWhileStatement(nil, nil))
	loop := core.NewNode(statements.NewDoWhileStatement(nil, nil))
	header := core.NewNode(&statements.ConditionStatement{})
	body := core.NewNode(&statements.ConditionStatement{})
	exit := core.NewNode(&statements.ConditionStatement{})
	root.Id, outer.Id, preheader.Id, loop.Id, header.Id, body.Id, exit.Id = 0, 1, 2, 3, 4, 5, 6
	root.AddNext(outer)
	outer.AddNext(preheader)
	preheader.AddNext(loop)
	loop.AddNext(header)
	header.AddNext(body)
	header.AddNext(exit) // `return`: no normal fall-through
	body.AddNext(loop)   // inner back edge
	body.AddNext(outer)  // `continue OUTER`
	dom := GenerateDominatorTree(root)
	for _, excludePreHeader := range []bool{false, true} {
		set := circleElementSet(loop, header, dom, excludePreHeader)
		for name, n := range map[string]*core.Node{"root": root, "outer": outer, "preheader": preheader} {
			if set.Has(n) {
				t.Fatalf("excludePreHeader=%v: strict dominator %s entered the inner loop body", excludePreHeader, name)
			}
		}
		if !set.Has(header) || !set.Has(body) {
			t.Fatalf("excludePreHeader=%v: inner loop lost its own header or body", excludePreHeader)
		}
	}
}
