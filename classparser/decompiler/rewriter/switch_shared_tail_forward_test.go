package rewriter

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	"github.com/yaklang/javajive/internal/omap"
)

func TestSwitchSharedTailForwardExit(t *testing.T) {
	root := core.NewNode(statements.NewMiddleStatement("start", nil))
	m := NewRootStatementManager(root)
	m.SetOriginalExceptionTable(nil)
	node := func(pc int, st statements.Statement) *core.Node {
		n := m.NewNode(st)
		n.OriginPC, n.HasOriginPC = pc, true
		return n
	}
	cond := func(pc int) *core.Node {
		return node(pc, &statements.ConditionStatement{Condition: values.NewJavaLiteral(true, types.NewJavaPrimer(types.JavaBoolean))})
	}
	effect := func(pc int) *core.Node { return node(pc, statements.NewExpressionStatement(layerTestCall(pc))) }
	outer := cond(800)
	owner := node(853, statements.NewMiddleStatement(statements.MiddleSwitch, []any{nil, values.NewJavaLiteral(1, types.NewJavaPrimer(types.JavaInteger))}))
	a, b, tail, test, work, exit := effect(880), effect(913), effect(978), cond(990), effect(1000), effect(1200)
	owner.SwitchCases = omap.NewEmptyOrderedMap[int, *core.Node]()
	owner.SwitchCases.Set(1, a)
	owner.SwitchCases.Set(2, b)
	owner.SwitchDefault = exit
	root.AddNext(outer)
	outer.AddNext(owner)
	outer.AddNext(exit)
	owner.AddNext(a)
	owner.AddNext(b)
	owner.AddNext(exit)
	a.AddNext(tail)
	b.AddNext(tail)
	tail.AddNext(test)
	test.AddNext(work)
	test.AddNext(exit)
	work.AddNext(exit)
	exit.AddNext(node(1210, statements.NewReturnStatement(nil)))
	if err := m.Rewrite(); err != nil {
		t.Fatal(err)
	}
	nodes, err := m.ToStatements(func(*core.Node) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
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
	inspect(core.NodesToStatements(nodes))
	if owner.MergeNode != tail || block == nil || block.Label == "" || len(block.Body) != 3 || block.Body[1] != tail.Statement || countTail != 1 || countExit != 1 {
		t.Fatalf("shared tail or outer exit misplaced: block %v, tail %d, exit %d", block, countTail, countExit)
	}
	after, ok := block.Body[2].(*statements.IfStatement)
	if !ok || len(after.IfBody)+len(after.ElseBody) != 1 {
		t.Fatalf("shared post-case decision has unexpected branches: %v", block.Body[2])
	}
	if len(after.IfBody) == 1 && after.IfBody[0] != work.Statement || len(after.ElseBody) == 1 && after.ElseBody[0] != work.Statement {
		t.Fatal("post-case branch lost its original work")
	}
	sw, ok := block.Body[0].(*statements.SwitchStatement)
	if !ok || len(sw.Cases) != 3 {
		t.Fatalf("missing switch cases: %v", block.Body[0])
	}
	for _, arm := range sw.Cases {
		if len(arm.Body) == 0 {
			t.Fatal("unexpected fallthrough")
		}
		kind, label, ok := sourceTransferKind(arm.Body[len(arm.Body)-1])
		if !ok || kind != "break" || arm.IsDefault && label != block.Label || !arm.IsDefault && label != "" {
			t.Fatalf("case %d default=%t ended in %q %q", arm.IntValue, arm.IsDefault, kind, label)
		}
		if !arm.IsDefault && (len(arm.Body) != 2 || arm.Body[0] != owner.SwitchCases.GetMust(arm.IntValue).Statement) {
			t.Fatalf("case %d lost its own effect", arm.IntValue)
		}
	}
}
