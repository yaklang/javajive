package rewriter

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestSynchronizeRewriterPairsAcrossLeadingPrefix(t *testing.T) {
	lockRef := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.lang.Object"))
	lockRef.IsParam = true
	tmpRef := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.lang.Object"))
	bodyCall := statements.NewExpressionStatement(numericConversionCall(20))

	// 1. Positive case: monitor_enter -> SourceAnchorStatement -> pure local AssignStatement (even with IsTryCatch=true) -> TryCatchStatement.
	entry := core.NewNode(statements.NewMiddleStatement("start", nil))
	entry.Id = 0
	monEnter := core.NewNode(statements.NewMiddleStatement("monitor_enter", lockRef))
	monEnter.Id = 1
	anchor := core.NewNode(statements.NewSourceAnchorStatement())
	anchor.Id = 2
	pureAssign := statements.NewAssignStatement(tmpRef, values.JavaNull, true)
	assignNode := core.NewNode(pureAssign)
	assignNode.Id = 3
	assignNode.IsTryCatch = true

	tryStmt := &statements.TryCatchStatement{
		TryBody: []statements.Statement{
			bodyCall,
			statements.NewMiddleStatement("monitor_exit", lockRef),
		},
		Exception:   []*values.JavaRef{values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.lang.Throwable"))},
		CatchBodies: [][]statements.Statement{{statements.NewMiddleStatement("monitor_exit", lockRef)}},
	}
	tryNode := core.NewNode(tryStmt)
	tryNode.Id = 4
	exit := core.NewNode(statements.NewMiddleStatement("end", nil))
	exit.Id = 5

	entry.AddNext(monEnter)
	monEnter.AddNext(anchor)
	anchor.AddNext(assignNode)
	assignNode.AddNext(tryNode)
	tryNode.AddNext(exit)

	mgr := &RewriteManager{}
	if err := SynchronizeRewriter(mgr, monEnter); err != nil {
		t.Fatalf("SynchronizeRewriter: %v", err)
	}
	if len(entry.Next) != 1 {
		t.Fatalf("entry.Next len = %d, want 1", len(entry.Next))
	}
	syn, ok := entry.Next[0].Statement.(*statements.SynchronizedStatement)
	if !ok {
		t.Fatalf("expected SynchronizedStatement, got %T", entry.Next[0].Statement)
	}
	if len(syn.Body) != 2 || syn.Body[0] != pureAssign || syn.Body[1] != bodyCall {
		t.Fatalf("unexpected synchronized body: got %d statements (%#v)", len(syn.Body), syn.Body)
	}
	if len(entry.Next[0].Next) != 1 || entry.Next[0].Next[0] != exit {
		t.Fatalf("expected synchronized node to link directly to exit, got %v", entry.Next[0].Next)
	}

	// 2. Negative case: effectful/throwing RHS must NOT be absorbed across monitor_enter.
	badEnter := core.NewNode(statements.NewMiddleStatement("monitor_enter", lockRef))
	effectAssign := core.NewNode(statements.NewAssignStatement(tmpRef, numericConversionCall(10), true))
	badTry := core.NewNode(tryStmt)
	badEnter.AddNext(effectAssign)
	effectAssign.AddNext(badTry)
	if _, _, tc := collectLeadingTryForMonitor(badEnter); tc != nil {
		t.Fatal("effectful AssignStatement before TryCatchStatement must be rejected")
	}

	// 3. Negative case: multi-predecessor prefix node must be rejected.
	mpEnter := core.NewNode(statements.NewMiddleStatement("monitor_enter", lockRef))
	mpOther := core.NewNode(statements.NewSourceAnchorStatement())
	mpAssign := core.NewNode(pureAssign)
	mpTry := core.NewNode(tryStmt)
	mpEnter.AddNext(mpAssign)
	mpOther.AddNext(mpAssign)
	mpAssign.AddNext(mpTry)
	if _, _, tc := collectLeadingTryForMonitor(mpEnter); tc != nil {
		t.Fatal("multi-predecessor prefix node must be rejected")
	}

	// 4. Negative case: IsCatchStart prefix node must be rejected.
	csEnter := core.NewNode(statements.NewMiddleStatement("monitor_enter", lockRef))
	csAssign := core.NewNode(pureAssign)
	csAssign.IsCatchStart = true
	csTry := core.NewNode(tryStmt)
	csEnter.AddNext(csAssign)
	csAssign.AddNext(csTry)
	if _, _, tc := collectLeadingTryForMonitor(csEnter); tc != nil {
		t.Fatal("IsCatchStart prefix node must be rejected")
	}
}
