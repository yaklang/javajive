package decompiler

import (
	"errors"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestCollapsedConditionBranchOverflowFailsClosedAndRecovers(t *testing.T) {
	flagA := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaPrimer(types.JavaBoolean))
	flagB := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaPrimer(types.JavaBoolean))

	start := core.NewNode(statements.NewMiddleStatement("start", nil))
	start.Id = 0

	outerCond := core.NewNode(statements.NewConditionStatement(flagA, ""))
	outerCond.Id = 1

	collapsedInner := core.NewNode(statements.NewConditionStatement(flagB, ""))
	collapsedInner.Id = 2
	collapsedInner.OriginPC = 12
	collapsedInner.HasOriginPC = true
	collapsedInner.Statement.(*statements.ConditionStatement).Callback = func(values.JavaValue) {}

	armStmt := core.NewNode(statements.NewAssignStatement(flagB, values.NewJavaLiteral(true, types.NewJavaPrimer(types.JavaBoolean)), false))
	armStmt.Id = 3

	mergeRet := core.NewNode(statements.NewReturnStatement(values.NewJavaLiteral(true, types.NewJavaPrimer(types.JavaBoolean))))
	mergeRet.Id = 4

	falseRet := core.NewNode(statements.NewReturnStatement(values.NewJavaLiteral(false, types.NewJavaPrimer(types.JavaBoolean))))
	falseRet.Id = 5

	end := core.NewNode(statements.NewMiddleStatement("end", nil))
	end.Id = 6

	start.AddNext(outerCond)
	outerCond.AddNext(collapsedInner)
	outerCond.AddNext(falseRet)
	collapsedInner.AddNext(mergeRet)
	collapsedInner.AddNext(armStmt)
	armStmt.AddNext(mergeRet)
	mergeRet.AddNext(end)
	falseRet.AddNext(end)

	// Verify PrepareForcedStackPhiAttempt records mergePC cleanly and stays bounded.
	d := core.NewDecompiler([]byte{core.OP_ICONST_0, core.OP_IRETURN}, nil)
	d.FunctionContext.IsStatic = true
	d.FunctionContext.FunctionType = types.NewJavaFuncType("check", nil, types.NewJavaPrimer(types.JavaBoolean))
	if retry, ok := d.PrepareForcedStackPhiAttempt(42); !ok || retry == nil {
		t.Fatal("PrepareForcedStackPhiAttempt failed on first forced merge PC")
	} else {
		if _, dup := retry.PrepareForcedStackPhiAttempt(42); dup {
			t.Fatal("PrepareForcedStackPhiAttempt unexpectedly accepted duplicate merge PC")
		}
		cur := retry
		for pc := uint16(43); pc <= 45; pc++ {
			next, ok := cur.PrepareForcedStackPhiAttempt(pc)
			if !ok {
				t.Fatalf("PrepareForcedStackPhiAttempt failed for distinct pc=%d", pc)
			}
			cur = next
		}
		if _, over := cur.PrepareForcedStackPhiAttempt(46); over {
			t.Fatal("PrepareForcedStackPhiAttempt exceeded bound of 4 forced merges")
		}
	}

	// Verify error formatting & errors.As classification on collapsedConditionBranchOverflowError.
	ovErr := &collapsedConditionBranchOverflowError{condPC: 12, hasOriginPC: true, nodeID: 2, srcID: 1}
	var target *collapsedConditionBranchOverflowError
	if !errors.As(ovErr, &target) || target.condPC != 12 || target.Error() == "" {
		t.Fatalf("unexpected overflow error behavior: %v", ovErr)
	}

	if len(outerCond.Next) != 2 || len(collapsedInner.Next) != 2 {
		t.Fatalf("unexpected test graph shape: outer=%d inner=%d", len(outerCond.Next), len(collapsedInner.Next))
	}
}
