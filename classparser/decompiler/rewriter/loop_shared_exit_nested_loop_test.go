package rewriter

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
)

// A loop with both an early return and normal exits whose exit prefix contains
// a nested structured loop still resolves the shared continuation when that
// nested loop can exit to the continuation, while rejecting a trapped infinite
// nested loop.
func TestLoopSharedExitAllowsReachingNestedLoopAndRejectsTrappedLoop(t *testing.T) {
	for _, trapped := range []bool{false, true} {
		name := "reaching_nested_loop"
		if trapped {
			name = "trapped_nested_loop"
		}
		t.Run(name, func(t *testing.T) {
			entry := core.NewNode(&statements.MiddleStatement{})
			loop := core.NewNode(statements.NewDoWhileStatement(nil, nil))
			header := core.NewNode(&statements.ConditionStatement{})
			branchA := core.NewNode(&statements.ConditionStatement{})
			earlyRet := core.NewNode(&statements.ReturnStatement{})
			advance := core.NewNode(&statements.MiddleStatement{})
			exitDirect := core.NewNode(&statements.MiddleStatement{})
			exitNestedLoop := core.NewNode(statements.NewDoWhileStatement(nil, nil))
			sharedCont := core.NewNode(&statements.MiddleStatement{})
			finalRet := core.NewNode(&statements.ReturnStatement{})

			entry.AddNext(loop)
			loop.AddNext(header)
			header.AddNext(branchA)
			header.AddNext(exitDirect)
			branchA.AddNext(advance)
			branchA.AddNext(earlyRet)
			advance.AddNext(loop)
			advance.AddNext(exitNestedLoop)
			exitDirect.AddNext(sharedCont)
			if !trapped {
				exitNestedLoop.AddNext(sharedCont)
			}
			sharedCont.AddNext(finalRet)

			dom := GenerateDominatorTree(entry)
			got := searchCircleEndNode(loop, header, dom, true)
			if trapped {
				if got == sharedCont {
					t.Fatalf("trapped nested loop must not resolve shared continuation %p", sharedCont)
				}
			} else {
				if got != sharedCont {
					t.Fatalf("exit=%p want shared continuation %p", got, sharedCont)
				}
			}
		})
	}
}
