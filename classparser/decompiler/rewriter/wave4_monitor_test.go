package rewriter

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	utils2 "github.com/yaklang/javajive/internal/utils"
)

func TestWave4TrailingMonitorExitAtBoundaryAndCollection(t *testing.T) {
	v := values.NewCustomValue(func(*class_context.ClassContext) string { return "tmp" }, func() types.JavaType { return types.NewJavaClass("java.lang.Object") })
	tryNode := core.NewNode(&statements.TryCatchStatement{})
	assignNode := core.NewNode(statements.NewAssignStatement(v, v, false))
	exitStmt := statements.NewOriginalMonitorStatement("monitor_exit", v, 20, 10)
	exitNode := core.NewNode(exitStmt)
	afterNode := core.NewNode(&statements.ExpressionStatement{})

	tryNode.AddNext(assignNode)
	assignNode.AddNext(exitNode)
	exitNode.AddNext(afterNode)

	if got := trailingMonitorExitAtBoundary(assignNode); got != exitNode {
		t.Fatalf("trailingMonitorExitAtBoundary = %v, want exitNode", got)
	}
	trailing, gotExit, ok := collectTrailingMonitorExit(tryNode, 10, true)
	if !ok || gotExit != exitNode || len(trailing) != 1 {
		t.Fatalf("collectTrailingMonitorExit(matching owner) = (%d stmts, %v, %v), want (1, exitNode, true)", len(trailing), gotExit, ok)
	}
	// Mismatched monitor owner must be rejected.
	if _, _, ok := collectTrailingMonitorExit(tryNode, 99, true); ok {
		t.Fatal("collectTrailingMonitorExit must reject mismatched monitor owner")
	}
	// Unpaired monitor_exit (e.g. closed outside catch-all range) is still accepted.
	unpairedExit := core.NewNode(&statements.MiddleStatement{Flag: "monitor_exit"})
	tryNode2 := core.NewNode(&statements.TryCatchStatement{})
	copyNode2 := core.NewNode(statements.NewAssignStatement(v, v, false))
	tryNode2.AddNext(copyNode2)
	copyNode2.AddNext(unpairedExit)
	unpairedExit.AddNext(core.NewNode(&statements.ExpressionStatement{}))
	if trailing2, gotExit2, ok2 := collectTrailingMonitorExit(tryNode2, 10, true); !ok2 || gotExit2 != unpairedExit || len(trailing2) != 1 {
		t.Fatalf("collectTrailingMonitorExit(unpaired) = (%d, %v, %v), want (1, unpairedExit, true)", len(trailing2), gotExit2, ok2)
	}
}

func TestWave4ProtectedMonitorLoopExitNodesKeepsBreakReleaseInLoop(t *testing.T) {
	lockVal := values.NewCustomValue(func(*class_context.ClassContext) string { return "lock" }, func() types.JavaType { return types.NewJavaClass("java.lang.Object") })
	header := core.NewNode(statements.NewDoWhileStatement(nil, nil))
	enterStmt := statements.NewOriginalMonitorStatement("monitor_enter", lockVal, 10, 10)
	enterNode := core.NewNode(enterStmt)
	enterNode.HasOriginPC, enterNode.OriginPC = true, 10

	region := core.NewNode(&statements.MiddleStatement{Flag: statements.MiddleTryStart})
	region.HasProtectedRange, region.ProtectedStartPC, region.ProtectedEndPC = true, 12, 26

	handler := core.NewNode(&statements.ExpressionStatement{})
	handler.IsCatchStart, handler.HasOriginPC, handler.OriginPC = true, true, 30
	handler.CatchHandler = &statements.CatchHandler{
		EntryPC:         30,
		CatchAll:        true,
		ProtectedRanges: [][2]int{{12, 26}},
	}

	cond := core.NewNode(&statements.ConditionStatement{
		Condition: values.NewJavaLiteral(true, types.NewJavaPrimer(types.JavaBoolean)),
	})
	cond.HasOriginPC, cond.OriginPC = true, 14

	// Normal loop-continue arm releases monitor and jumps back to header.
	contExitStmt := statements.NewOriginalMonitorStatement("monitor_exit", lockVal, 24, 10)
	contExit := core.NewNode(contExitStmt)
	contExit.HasOriginPC, contExit.OriginPC = true, 24

	// Break arm performs a protected assignment then releases the same monitor outside the loop.
	v := values.NewCustomValue(func(*class_context.ClassContext) string { return "done" }, func() types.JavaType { return types.NewJavaPrimer(types.JavaBoolean) })
	breakBody := core.NewNode(statements.NewAssignStatement(v, values.NewJavaLiteral(true, types.NewJavaPrimer(types.JavaBoolean)), false))
	breakBody.HasOriginPC, breakBody.OriginPC = true, 18
	breakExitStmt := statements.NewOriginalMonitorStatement("monitor_exit", lockVal, 22, 10)
	breakExit := core.NewNode(breakExitStmt)
	breakExit.HasOriginPC, breakExit.OriginPC = true, 22
	postLoop := core.NewNode(&statements.ExpressionStatement{})
	postLoop.HasOriginPC, postLoop.OriginPC = true, 40

	header.AddNext(enterNode)
	enterNode.AddNext(region)
	region.AddNext(cond)
	region.AddNext(handler)
	cond.AddNext(contExit)
	cond.AddNext(breakBody)
	contExit.AddNext(header)
	breakBody.AddNext(breakExit)
	breakExit.AddNext(postLoop)
	handler.AddNext(postLoop)

	cyclic := utils2.NewSet[*core.Node]()
	cyclic.AddList([]*core.Node{header, enterNode, region, cond, contExit, handler})

	extra := protectedMonitorLoopExitNodes(region, header, cyclic)
	foundBody, foundExit, foundPost := false, false, false
	for _, n := range extra {
		if n == breakBody {
			foundBody = true
		}
		if n == breakExit {
			foundExit = true
		}
		if n == postLoop {
			foundPost = true
		}
	}
	if !foundBody || !foundExit || foundPost {
		t.Fatalf("protectedMonitorLoopExitNodes: foundBody=%v foundExit=%v foundPost=%v (want true, true, false)", foundBody, foundExit, foundPost)
	}
}
