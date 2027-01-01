package rewriter

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestLongtailR30ECJNestedTryCatchThrowableFinallyRecovery(t *testing.T) {
	t.Run("try_rewriter_non_terminating_throwable_catch_merges_at_normal_cleanup", func(t *testing.T) {
		start := &core.Node{Statement: statements.NewMiddleStatement("start", nil)}
		m := NewRootStatementManager(start)
		m.SetOriginalExceptionTable([]*core.ExceptionTableEntry{
			{StartPc: 10, EndPc: 24, HandlerPc: 27, CatchType: 5},
		})
		end := m.NewNode(statements.NewMiddleStatement("end", nil))

		tryStart := m.NewNode(statements.NewMiddleStatement(statements.MiddleTryStart, nil))
		tryStart.HasProtectedRange = true
		tryStart.ProtectedStartPC = 10
		tryStart.ProtectedEndPC = 24

		tryWork := exprNode(m, "tryWork", 14)

		throwableType := types.NewJavaClass("java.lang.Throwable")
		catchVar := values.NewJavaRef(utils.NewRootVariableId(), nil, throwableType)
		excPlaceholder := values.NewCustomValue(
			func(*class_context.ClassContext) string { return "ex0" },
			func() types.JavaType { return throwableType },
		)
		excPlaceholder.Flag = "exception"
		catchStart := m.NewNode(&statements.AssignStatement{LeftValue: catchVar, JavaValue: excPlaceholder, IsFirst: true})
		catchStart.IsCatchStart = true
		catchStart.OriginPC = 27
		catchStart.HasOriginPC = true
		catchStart.CatchHandler = &statements.CatchHandler{
			EntryPC:         27,
			CatchAll:        false,
			ProtectedRanges: [][2]int{{10, 24}},
		}
		catchLog := exprNode(m, "logError", 29)
		jumpCleanup := m.NewNode(statements.NewGOTOStatement())
		jumpCleanup.OriginPC = 24
		jumpCleanup.HasOriginPC = true
		normalCleanup := exprNode(m, "restoreFlag", 40)
		ret := retIntNode(m, 0, 44)
		ret.AddNext(end)

		tryStart.ProtectedEnd = jumpCleanup
		start.AddNext(tryStart)
		m.TryNodes = []*core.Node{tryStart}
		tryStart.AddNext(tryWork)
		tryStart.AddNext(catchStart)
		tryWork.AddNext(jumpCleanup)
		jumpCleanup.AddNext(normalCleanup)
		catchStart.AddNext(catchLog)
		catchLog.AddNext(normalCleanup)
		normalCleanup.AddNext(ret)
		m.refreshDominatorsShared()

		if err := TryRewriter(m, tryStart); err != nil {
			t.Fatalf("expected TryRewriter to structure non-terminating catch(Throwable) merging at normalCleanup: %v", err)
		}
		if len(start.Next) != 1 {
			t.Fatalf("expected single start successor, got %d", len(start.Next))
		}
		tryNode := start.Next[0]
		tc, ok := tryNode.Statement.(*statements.TryCatchStatement)
		if !ok || tc == nil {
			t.Fatalf("expected TryCatchStatement at start.Next[0], got %T", tryNode.Statement)
		}
		if len(tryNode.Next) != 1 || tryNode.Next[0] != normalCleanup {
			t.Fatalf("expected structured try node to continue solely to normalCleanup, got %+v", tryNode.Next)
		}
		if len(tc.CatchBodies) != 1 || len(tc.CatchBodies[0]) != 1 {
			t.Fatalf("unexpected catch body size: catchBodies=%d catch0=%d", len(tc.CatchBodies), len(tc.CatchBodies[0]))
		}
	})

	t.Run("fallthrough_tail_factors_continuation_after_single_nested_try_catch", func(t *testing.T) {
		tr := primaryResourceFixture()
		normalTry := tr.TryBody[0]
		resObj := normalTry.(*statements.ExpressionStatement).Expression.(*values.FunctionCallExpression).Object
		normalCatch := statements.NewExpressionStatement(&values.FunctionCallExpression{
			Object:       resObj,
			ClassName:    "example/Resource",
			FunctionName: "finish",
			Descriptor:   "()V",
			Kind:         values.InvokeVirtual,
			OriginPC:     22,
			HasOriginPC:  true,
			FuncType:     types.NewJavaFuncType("()V", nil, types.NewJavaPrimer(types.JavaVoid)),
		})

		innerEx := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.lang.Exception"))
		innerTry := &statements.TryCatchStatement{
			TryBody:   []statements.Statement{statements.NewExpressionStatement(layerTestCall(6)), normalTry},
			Exception: []*values.JavaRef{innerEx},
			Handlers: []statements.CatchHandler{
				{EntryPC: 14, CatchAll: false, ProtectedRanges: [][2]int{{4, 12}}},
			},
			CatchBodies: [][]statements.Statement{{statements.NewExpressionStatement(layerTestCall(16)), normalCatch}},
		}
		postFinallyTail := statements.NewExpressionStatement(layerTestCall(100))
		tr.TryBody = []statements.Statement{innerTry, postFinallyTail}

		tail := factorFinallyFallthroughTail(tr)
		if len(tail) != 1 || tail[0] != postFinallyTail {
			t.Fatalf("expected factorFinallyFallthroughTail to split postFinallyTail after single nested TryCatchStatement, got %+v", tail)
		}
		if len(tr.TryBody) != 1 || tr.TryBody[0] != innerTry {
			t.Fatalf("expected tr.TryBody to retain solely innerTry, got %+v", tr.TryBody)
		}

		// Plain 2-statement TryBody without nested TryCatchStatement must keep minSplit=2 guard.
		plainOuter := primaryResourceFixture()
		plainOuter.TryBody = []statements.Statement{plainOuter.TryBody[0], postFinallyTail}
		if got := factorFinallyFallthroughTail(plainOuter); got != nil {
			t.Fatalf("expected plain 2-statement TryBody to keep minSplit=2 guard, got %+v", got)
		}
	})
}
