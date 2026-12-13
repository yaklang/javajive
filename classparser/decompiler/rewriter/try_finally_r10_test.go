package rewriter

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestCatchAllFinallyEnclosingLoopTransferDischargesCleanup(t *testing.T) {
	for _, variant := range []string{"unlabeled continue", "unlabeled break", "outer labeled continue", "inner labeled continue", "missing cleanup"} {
		t.Run(variant, func(t *testing.T) {
			tr := finallyFixture()
			cleanup := tr.TryBody[1]
			work := tr.TryBody[0]
			var transfer *statements.CustomStatement
			switch variant {
			case "unlabeled continue":
				transfer = statements.NewSourceTransferStatement("continue", "")
			case "unlabeled break":
				transfer = statements.NewSourceTransferStatement("break", "")
			case "outer labeled continue":
				transfer = statements.NewSourceTransferStatement("continue", "OUTER")
			case "inner labeled continue":
				transfer = statements.NewSourceTransferStatement("continue", "INNER")
			case "missing cleanup":
				transfer = statements.NewSourceTransferStatement("continue", "")
			}

			if variant == "inner labeled continue" {
				innerLoop := statements.NewDoWhileStatement(
					values.NewJavaLiteral(true, types.NewJavaPrimer(types.JavaBoolean)),
					[]statements.Statement{work, cleanup, transfer},
				)
				innerLoop.Label = "INNER"
				tr.TryBody = []statements.Statement{innerLoop, cleanup, tr.TryBody[2]}
			} else if variant == "missing cleanup" {
				tr.TryBody = []statements.Statement{work, transfer}
			} else {
				elseCall := *cleanup.(*statements.ExpressionStatement).Expression.(*values.FunctionCallExpression)
				elseCall.OriginPC = 14
				elseCleanup := statements.NewExpressionStatement(&elseCall)
				tr.TryBody = []statements.Statement{
					statements.NewIfStatement(
						values.NewJavaLiteral(true, types.NewJavaPrimer(types.JavaBoolean)),
						[]statements.Statement{work, cleanup, tr.TryBody[2]},
						[]statements.Statement{elseCleanup, transfer},
					),
				}
			}

			view, ok := RecoverCatchAllFinally(tr)
			want := variant == "unlabeled continue" || variant == "unlabeled break" || variant == "outer labeled continue"
			if ok != want {
				t.Fatalf("variant=%q recovered=%v want=%v", variant, ok, want)
			}
			if ok {
				ifStmt := view.TryBody[0].(*statements.IfStatement)
				if len(ifStmt.ElseBody) != 1 || ifStmt.ElseBody[0] != transfer {
					t.Fatalf("expected else branch to retain only transfer, got %d statements", len(ifStmt.ElseBody))
				}
				if len(view.Cleanup) != 1 {
					t.Fatalf("expected 1 cleanup statement, got %d", len(view.Cleanup))
				}
			}
		})
	}
}

func TestCatchAllFinallyOuterLocalFieldStoreCleanup(t *testing.T) {
	for _, declaredInsideTry := range []bool{false, true} {
		tr := finallyFixture()
		holder := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("example.Holder"))
		holder.Id.SetName("holder")
		fieldType := types.NewJavaClass("java.lang.Thread")
		storeAt := func(pc int) *statements.AssignStatement {
			rm := values.NewRefMember(holder, "owner", fieldType)
			st := statements.NewAssignStatement(rm, values.JavaNull, false)
			st.OriginPC, st.HasOriginPC = pc, true
			return st
		}
		if declaredInsideTry {
			decl := statements.NewAssignStatement(holder, values.JavaNull, true)
			decl.OriginPC, decl.HasOriginPC = 11, true
			tr.TryBody = []statements.Statement{tr.TryBody[0], decl, storeAt(12), tr.TryBody[2]}
		} else {
			tr.TryBody = []statements.Statement{tr.TryBody[0], storeAt(12), tr.TryBody[2]}
		}
		tr.CatchBodies[1][0] = storeAt(42)

		view, ok := RecoverCatchAllFinally(tr)
		if ok == declaredInsideTry {
			t.Fatalf("declaredInsideTry=%v recovered=%v", declaredInsideTry, ok)
		}
		if ok && len(view.Cleanup) != 1 {
			t.Fatalf("expected 1 cleanup store, got %d", len(view.Cleanup))
		}
	}
}

func TestFinallyConsumesSharedReturnUnwrapsSlotValue(t *testing.T) {
	tr, tail := sharedFinallyReturnFixture()
	origNull := values.NewOriginalNullLiteral(44)
	slotNull := values.NewSlotValue(origNull, origNull.Type())
	tr.TryBody[2].(*statements.ReturnStatement).JavaValue = slotNull
	tr.CatchBodies[0][2].(*statements.ReturnStatement).JavaValue = slotNull
	tail.JavaValue = slotNull
	if !FinallyConsumesSharedReturn(tr, tail) {
		t.Fatal("FinallyConsumesSharedReturn must unwrap SlotValue around original null literal")
	}
}
