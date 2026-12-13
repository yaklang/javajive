package rewriter

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	coreutils "github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestSwitchFallthroughCaseEntryNotSplitBySharedLiteralPhiOrExpression(t *testing.T) {
	intType := types.NewJavaPrimer(types.JavaInteger)
	local := values.NewJavaRef(&coreutils.VariableId{Name: "var2"}, nil, intType)

	// Build a switch where case 1 has an `if` that either runs case 1's body or
	// falls through into case 2's entry statement (a literal local assignment or
	// expression statement). Splitting case 2's entry onto the falling-through
	// edge would break case 2's dominance over case 2's tail and orphan the tail.
	for _, kind := range []string{"literal_phi", "expression"} {
		t.Run(kind, func(t *testing.T) {
			root := jumpTestNode("root")
			sw := core.NewNode(statements.NewMiddleStatement(statements.MiddleSwitch, nil))
			cond := core.NewNode(&statements.ConditionStatement{})
			case1Body := jumpTestNode("case1_body")
			var case2Entry *core.Node
			if kind == "literal_phi" {
				assign := statements.NewAssignStatement(local, values.NewJavaLiteral(11, intType), false)
				assign.OriginPC, assign.HasOriginPC = 30, true
				case2Entry = core.NewNode(assign)
			} else {
				case2Entry = core.NewNode(statements.NewExpressionStatement(values.NewJavaLiteral(11, intType)))
			}
			case2Tail := jumpTestNode("case2_tail")
			merge := jumpTestNode("merge")

			cond.OriginPC, cond.HasOriginPC = 20, true
			case2Entry.OriginPC, case2Entry.HasOriginPC = 30, true
			case2Tail.OriginPC, case2Tail.HasOriginPC = 35, true

			root.AddNext(sw)
			sw.AddNext(cond)       // case 1 entry
			sw.AddNext(case2Entry) // case 2 entry (direct switch successor)
			cond.AddNext(case1Body)
			cond.AddNext(case2Entry) // fallthrough from case 1 into case 2
			cond.TrueNode = func() *core.Node { return cond.Next[0] }
			cond.FalseNode = func() *core.Node { return cond.Next[1] }
			case1Body.AddNext(merge)
			case2Entry.AddNext(case2Tail)
			case2Tail.AddNext(merge)

			manager := NewRootStatementManager(root)
			manager.originalHandlersKnown = true
			manager.SwitchNode = []*core.Node{sw}
			manager.DominatorMap = GenerateDominatorTree(root)

			if !isUnstructuredSwitchCaseEntry(manager, case2Entry) {
				t.Fatal("expected isUnstructuredSwitchCaseEntry to return true for direct switch case entry")
			}

			before := len(case2Entry.Source)
			splitSharedLiteralPhiStores(manager, cond)
			splitSharedFallthroughExpression(manager, cond)

			if len(case2Entry.Source) != before {
				t.Fatalf("case 2 entry was split: sources went from %d to %d", before, len(case2Entry.Source))
			}
			if cond.Next[1] != case2Entry {
				t.Fatalf("fallthrough edge was redirected away from case 2 entry")
			}

			// Once the switch is wrapped into a SwitchStatement, the guard no longer blocks.
			sw.Statement = &statements.SwitchStatement{}
			if isUnstructuredSwitchCaseEntry(manager, case2Entry) {
				t.Fatal("expected isUnstructuredSwitchCaseEntry to return false after switch is structured")
			}
		})
	}
}
