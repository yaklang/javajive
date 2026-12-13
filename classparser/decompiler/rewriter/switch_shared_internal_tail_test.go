package rewriter

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	"github.com/yaklang/javajive/internal/omap"
)

func TestSwitchSharedInternalTailWithDefaultAndOuterExit(t *testing.T) {
	// Models a switch where two arms (case 1, case 2) branch to a switch-dominated
	// shared non-case-entry tail (sharedTail) that exits to outerExit, while case 3
	// exits directly to outerExit and default (defWork) also exits to outerExit.
	// An outer condition also bypasses the switch directly to outerExit.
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
	effect := func(pc int) *core.Node {
		return node(pc, statements.NewExpressionStatement(layerTestCall(pc)))
	}

	outer := cond(10)
	owner := node(20, statements.NewMiddleStatement(statements.MiddleSwitch, []any{nil, values.NewJavaLiteral(1, types.NewJavaPrimer(types.JavaInteger))}))
	c1 := effect(30)
	c2 := effect(40)
	c3 := effect(50)
	sharedTail := effect(60)
	defWork := effect(70)
	outerExit := effect(80)
	ret := node(90, statements.NewReturnStatement(nil))

	owner.SwitchCases = omap.NewEmptyOrderedMap[int, *core.Node]()
	owner.SwitchCases.Set(1, c1)
	owner.SwitchCases.Set(2, c2)
	owner.SwitchCases.Set(3, c3)
	owner.SwitchDefault = defWork

	root.AddNext(outer)
	outer.AddNext(owner)
	outer.AddNext(outerExit)
	owner.AddNext(c1)
	owner.AddNext(c2)
	owner.AddNext(c3)
	owner.AddNext(defWork)
	c1.AddNext(sharedTail)
	c2.AddNext(sharedTail)
	sharedTail.AddNext(outerExit)
	c3.AddNext(outerExit)
	defWork.AddNext(outerExit)
	outerExit.AddNext(ret)

	if err := m.Rewrite(); err != nil {
		t.Fatalf("Rewrite() failed: %v", err)
	}
	nodes, err := m.ToStatements(func(*core.Node) bool { return true })
	if err != nil {
		t.Fatalf("ToStatements() failed: %v", err)
	}
	stmts := core.NodesToStatements(nodes)

	var countTail, countDef, countExit, countC1, countC2, countC3 int
	var checkBreaks func(body []statements.Statement, inBreakable bool, labels map[string]bool)
	checkBreaks = func(body []statements.Statement, inBreakable bool, labels map[string]bool) {
		for _, st := range body {
			switch st {
			case sharedTail.Statement:
				countTail++
			case defWork.Statement:
				countDef++
			case outerExit.Statement:
				countExit++
			case c1.Statement:
				countC1++
			case c2.Statement:
				countC2++
			case c3.Statement:
				countC3++
			}
			if kind, label, ok := sourceTransferKind(st); ok && kind == "break" {
				if label == "" {
					if !inBreakable {
						t.Fatalf("unlabeled break emitted outside switch or loop: %#v", st)
					}
				} else if !labels[label] {
					t.Fatalf("labeled break %q emitted outside matching labeled block", label)
				}
			}
			switch s := st.(type) {
			case *statements.LabeledBlockStatement:
				nextLabels := make(map[string]bool, len(labels)+1)
				for k, v := range labels {
					nextLabels[k] = v
				}
				if s.Label != "" {
					nextLabels[s.Label] = true
				}
				checkBreaks(s.Body, inBreakable, nextLabels)
			case *statements.SwitchStatement, *statements.WhileStatement, *statements.DoWhileStatement, *statements.ForStatement:
				for _, child := range childStatementLists(st) {
					checkBreaks(*child, true, labels)
				}
			default:
				for _, child := range childStatementLists(st) {
					checkBreaks(*child, inBreakable, labels)
				}
			}
		}
	}
	checkBreaks(stmts, false, map[string]bool{})

	if countC1 != 1 || countC2 != 1 || countC3 != 1 || countTail != 1 || countDef != 1 || countExit != 1 {
		t.Fatalf("unexpected statement counts c1=%d c2=%d c3=%d tail=%d def=%d exit=%d",
			countC1, countC2, countC3, countTail, countDef, countExit)
	}
}
