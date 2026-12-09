package rewriter

import (
	"slices"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	"github.com/yaklang/javajive/internal/omap"
)

func TestSwitchRewriterExternalEmptyCaseEmitsBreakAndDistinctOffsets(t *testing.T) {
	for _, tc := range []struct {
		name            string
		distinctOffsets bool
	}{
		{name: "grouped_same_offset", distinctOffsets: false},
		{name: "interleaved_distinct_offsets", distinctOffsets: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := jumpTestNode("root")
			cond := core.NewNode(&statements.ConditionStatement{
				Condition: values.NewJavaLiteral(true, types.NewJavaPrimer(types.JavaBoolean)),
			})
			sel := values.NewJavaLiteral(0, types.NewJavaPrimer(types.JavaInteger))
			caseIdx := omap.NewEmptyOrderedMap[int, int]()
			caseIdx.Set(1, 0)
			caseIdx.Set(3, 0)
			caseIdx.Set(2, 1)
			offsets := omap.NewEmptyOrderedMap[int, int32]()
			if tc.distinctOffsets {
				// case 1 at offset 10, case 2 at offset 20, case 3 at offset 30, default at offset 40.
				offsets.Set(1, 10)
				offsets.Set(2, 20)
				offsets.Set(3, 30)
			} else {
				// case 1 and case 3 grouped at offset 10, case 2 at offset 20, default at offset 40.
				offsets.Set(1, 10)
				offsets.Set(3, 10)
				offsets.Set(2, 20)
			}
			swData := []any{caseIdx, sel, offsets, statements.SwitchDefault{Index: 2, Offset: 40}}
			sw := core.NewNode(&statements.MiddleStatement{Flag: statements.MiddleSwitch, Data: swData})
			sw.SwitchPrepared = true
			sw.SwitchHasProvedMerge = false
			sw.HasOriginPC, sw.OriginPC = true, 5

			extCont := jumpTestNode("afterIf()")
			extCont.HasOriginPC, extCont.OriginPC = true, 50
			endNode := core.NewNode(&statements.MiddleStatement{Flag: "end"})
			case2Ret := core.NewNode(statements.NewReturnStatement(values.NewJavaLiteral(-1, types.NewJavaPrimer(types.JavaInteger))))
			case2Ret.HasOriginPC, case2Ret.OriginPC = true, 20
			defRet := core.NewNode(statements.NewReturnStatement(values.NewJavaLiteral(-2, types.NewJavaPrimer(types.JavaInteger))))
			defRet.HasOriginPC, defRet.OriginPC = true, 40

			root.AddNext(cond)
			cond.AddNext(extCont)
			cond.AddNext(sw)
			// Switch successors: [0]=extCont (non-dominated!), [1]=case2Ret, [2]=defRet.
			sw.AddNext(extCont)
			sw.AddNext(case2Ret)
			sw.AddNext(defRet)
			case2Ret.AddNext(endNode)
			defRet.AddNext(endNode)
			extCont.AddNext(endNode)
			sw.MergeNode = defRet

			m := NewRootStatementManager(root)
			m.LoopRegionReducible = true
			m.DominatorMap = GenerateDominatorTree(root)

			if err := SwitchRewriter(m, sw); err != nil {
				t.Fatalf("SwitchRewriter: %v", err)
			}
			// Find the replacement SwitchStatement node wired from cond.
			var swNode *core.Node
			var swStmt *statements.SwitchStatement
			for _, nx := range cond.Next {
				if s, ok := nx.Statement.(*statements.SwitchStatement); ok {
					swNode = nx
					swStmt = s
				}
			}
			if swNode == nil || swStmt == nil {
				t.Fatal("missing SwitchStatement replacement node")
			}
			if !slices.Contains(swNode.Next, extCont) {
				t.Fatalf("switchNode lost edge to external continuation %v", extCont)
			}
			byVal := map[int]*statements.CaseItem{}
			for _, ci := range swStmt.Cases {
				if !ci.IsDefault {
					byVal[ci.IntValue] = ci
				}
			}
			hasBreak := func(ci *statements.CaseItem) bool {
				return ci != nil && len(ci.Body) == 1 && isBreakStatement(ci.Body[0])
			}
			if tc.distinctOffsets {
				// Distinct offsets interleaved around case 2: BOTH case 1 and case 3 need their own break.
				if !hasBreak(byVal[1]) || !hasBreak(byVal[3]) {
					t.Fatalf("distinct-offset empty cases must each break: case1=%v case3=%v", byVal[1].Body, byVal[3].Body)
				}
			} else {
				// Shared offset: case 1 grouped alias -> falls into case 3 which emits break before case 2.
				if len(byVal[1].Body) != 0 || !hasBreak(byVal[3]) {
					t.Fatalf("grouped-offset empty cases mismatch: case1=%v case3=%v", byVal[1].Body, byVal[3].Body)
				}
			}
		})
	}

	// Verify switchBodyHasOwnedBreak descends into LabeledBlockStatement.
	blk := statements.NewLabeledBlockStatement("BLK_1", []statements.Statement{
		statements.NewSourceTransferStatement("break", ""),
	})
	if !switchBodyHasOwnedBreak([]statements.Statement{blk}, "", true) {
		t.Fatal("expected bare break inside LabeledBlockStatement to belong to enclosing switch")
	}
}

func TestForwardSiblingRewriteOrderSchedulesLoopOrSwitchBeforeMultiExitSibling(t *testing.T) {
	truth := values.NewJavaLiteral(true, types.NewJavaPrimer(types.JavaBoolean))
	mkCond := func(pc int) *core.Node {
		n := core.NewNode(&statements.ConditionStatement{Condition: truth})
		n.HasOriginPC, n.OriginPC = true, pc
		return n
	}
	for _, variant := range []string{"proved_loop", "proved_switch_with_hidenext", "single_exit_sibling", "no_loop_or_switch", "hidenext_on_endpoint", "different_domain"} {
		t.Run(variant, func(t *testing.T) {
			root := mkCond(1)
			branch := mkCond(10)
			cont := mkCond(30)
			exit := jumpTestNode("exit")
			exit.HasOriginPC, exit.OriginPC = true, 90

			innerLoop := core.NewNode(statements.NewDoWhileStatement(truth, nil))
			innerLoop.HasOriginPC, innerLoop.OriginPC = true, 40
			loopBody := jumpTestNode("step")
			loopBody.HasOriginPC, loopBody.OriginPC = true, 45
			hideLeaf := core.NewNode(statements.NewSourceTransferStatement("break", ""))
			hideLeaf.HideNext = exit

			root.AddNext(branch)
			root.AddNext(cont)
			branch.AddNext(cont)
			if variant != "single_exit_sibling" {
				branch.AddNext(exit)
			}
			cont.AddNext(innerLoop)
			cont.AddNext(exit)
			innerLoop.AddNext(loopBody)
			loopBody.AddNext(exit)
			if variant == "proved_switch_with_hidenext" {
				loopBody.AddNext(hideLeaf)
			}
			if variant == "hidenext_on_endpoint" {
				cont.HideNext = exit
			}

			m := NewRootStatementManager(root)
			m.SetOriginalExceptionTable(nil)
			if variant == "different_domain" {
				m.SetOriginalExceptionTable([]*core.ExceptionTableEntry{{StartPc: 10, EndPc: 20, HandlerPc: 100, CatchType: 1}})
			}
			m.IfNodes = []*core.Node{root, branch, cont}
			switch variant {
			case "no_loop_or_switch":
				// Neither WhileNode nor SwitchNode.
			case "proved_switch_with_hidenext":
				m.SwitchNode = []*core.Node{innerLoop}
			default:
				m.WhileNode = []*core.Node{innerLoop}
			}
			m.DominatorMap = GenerateDominatorTree(root)
			// Force branch before cont in DominatorMap so base order puts branch first.
			m.DominatorMap[root] = []*core.Node{branch, cont, exit}

			keys := []*core.Node{root, branch, cont, innerLoop}
			base := m.TopologicalSortReverse(keys)
			out := forwardSiblingRewriteOrder(m, base)

			wantReordered := variant == "proved_loop" || variant == "proved_switch_with_hidenext"
			if wantReordered {
				if slices.Index(out, cont) > slices.Index(out, branch) || slices.Index(out, innerLoop) > slices.Index(out, cont) {
					t.Fatalf("expected cont subtree scheduled before branch; base=%v out=%v", base, out)
				}
			} else if !slices.Equal(out, base) {
				t.Fatalf("variant %s unexpectedly changed order", variant)
			}
		})
	}
}
