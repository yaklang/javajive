package rewriter

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestLongtailR21HideNextRetargetsWhenMergeNodeStructured(t *testing.T) {
	root := jumpTestNode("root")
	brk := core.NewNode(&statements.CustomStatement{Name: "break"})
	mergeIf := jumpTestNode("mergeIf")
	extraTarget := jumpTestNode("extraTarget")
	structuredIf := jumpTestNode("structuredIf")
	structuredExtra := jumpTestNode("structuredExtra")

	root.AddNext(brk)
	root.AddNext(mergeIf)
	root.AddNext(extraTarget)

	manager := NewRootStatementManager(root)
	manager.setHideNext(brk, mergeIf)
	brk.ExtraHideNext = []*core.Node{extraTarget}
	manager.registerHideNextNode(brk)

	manager.replaceStructuredNode(mergeIf, structuredIf)
	if brk.HideNext != structuredIf {
		t.Fatalf("HideNext was not retargeted to structured replacement: got %v, want %v", brk.HideNext, structuredIf)
	}

	manager.replaceStructuredNode(extraTarget, structuredExtra)
	if len(brk.ExtraHideNext) != 1 || brk.ExtraHideNext[0] != structuredExtra {
		t.Fatalf("ExtraHideNext was not retargeted to structured replacement: got %v, want [%v]", brk.ExtraHideNext, structuredExtra)
	}

	// Self-retarget must not create a HideNext self-cycle.
	manager.replaceStructuredNode(structuredIf, brk)
	if brk.HideNext == brk {
		t.Fatal("HideNext must not be retargeted to its own owner node")
	}
}

func TestLongtailR21FinallyCoveredFieldAssignAndDivRem(t *testing.T) {
	intType := types.NewJavaPrimer(types.JavaInteger)
	dblType := types.NewJavaPrimer(types.JavaDouble)
	strType := types.NewJavaClass("java.lang.String")

	mkTry := func(body []statements.Statement) *statements.TryCatchStatement {
		latch := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("demo.Latch"))
		latch.Id.SetName("latch")
		cleanupCall := func(pc int) statements.Statement {
			c := values.NewFunctionCallExpression(latch, &values.JavaClassMember{
				Name: "demo.Latch", Member: "done", Description: "()V",
			}, types.NewJavaFuncType("", nil, types.NewJavaPrimer(types.JavaVoid)))
			c.Kind = values.InvokeVirtual
			c.OriginPC, c.HasOriginPC = pc, true
			return statements.NewExpressionStatement(c)
		}
		caught := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.lang.Throwable"))
		caught.Id.SetName("ex")
		rethrow := &statements.CustomStatement{Name: "throw", ThrownValue: caught, OriginPC: 95, HasOriginPC: true}

		tryBody := append(append([]statements.Statement{}, body...), cleanupCall(50))
		return &statements.TryCatchStatement{
			TryBody:   tryBody,
			Exception: []*values.JavaRef{caught},
			CatchBodies: [][]statements.Statement{
				{cleanupCall(90), rethrow},
			},
			Handlers: []statements.CatchHandler{
				{EntryPC: 85, CatchAll: true, ProtectedRanges: [][2]int{{10, 40}}},
			},
		}
	}

	t.Run("covered_static_field_assignment_expression", func(t *testing.T) {
		field := &values.JavaClassMember{Name: "demo.State", Member: "last", Description: "I", HasOriginPC: true, OriginPC: 20}
		assign := values.NewAssignmentExpression(field, values.NewJavaLiteral(7, intType), 20, nil)
		assign.OriginPC, assign.HasOriginPC = 20, true
		tr := mkTry([]statements.Statement{statements.NewExpressionStatement(assign)})
		if _, ok := RecoverCatchAllFinally(tr); !ok {
			t.Fatal("expected covered static-field AssignmentExpression to recover finally")
		}
		// Uncovered PC must fail closed.
		assign.OriginPC = 45
		if _, ok := RecoverCatchAllFinally(tr); ok {
			t.Fatal("uncovered static-field AssignmentExpression must fail closed")
		}
	})

	t.Run("covered_instance_field_assignment_expression", func(t *testing.T) {
		recv := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("demo.Holder"))
		recv.Id.SetName("h")
		field := &values.RefMember{Object: recv, Member: "val", JavaType: intType, HasOriginPC: true, OriginPC: 22}
		assign := values.NewAssignmentExpression(field, values.NewJavaLiteral(9, intType), 22, nil)
		assign.OriginPC, assign.HasOriginPC = 22, true
		tr := mkTry([]statements.Statement{statements.NewExpressionStatement(assign)})
		if _, ok := RecoverCatchAllFinally(tr); !ok {
			t.Fatal("expected covered instance-field AssignmentExpression to recover finally")
		}
	})

	t.Run("covered_integer_div_rem_and_float_div", func(t *testing.T) {
		a := values.NewJavaRef(utils.NewRootVariableId(), nil, intType)
		a.Id.SetName("a")
		b := values.NewJavaRef(utils.NewRootVariableId(), nil, intType)
		b.Id.SetName("b")
		outInt := values.NewJavaRef(utils.NewRootVariableId(), nil, intType)
		outInt.Id.SetName("r")

		remCovered := values.NewOriginalIntegerTrapExpression(a, b, values.REM, intType, 25)
		stCovered := statements.NewAssignStatement(outInt, remCovered, true)
		stCovered.OriginPC, stCovered.HasOriginPC = 26, true
		if _, ok := RecoverCatchAllFinally(mkTry([]statements.Statement{stCovered})); !ok {
			t.Fatal("expected covered OriginalIntegerTrap REM to recover finally")
		}

		// Integer REM outside protected range must fail closed.
		remUncovered := values.NewOriginalIntegerTrapExpression(a, b, values.REM, intType, 45)
		stUncovered := statements.NewAssignStatement(outInt, remUncovered, true)
		stUncovered.OriginPC, stUncovered.HasOriginPC = 26, true
		if _, ok := RecoverCatchAllFinally(mkTry([]statements.Statement{stUncovered})); ok {
			t.Fatal("uncovered OriginalIntegerTrap REM must fail closed")
		}

		// Unwitnessed integer DIV (no OriginalIntegerTrap) must fail closed.
		divUnwitnessed := values.NewBinaryExpression(a, b, values.DIV, intType)
		stUnwitnessed := statements.NewAssignStatement(outInt, divUnwitnessed, true)
		stUnwitnessed.OriginPC, stUnwitnessed.HasOriginPC = 26, true
		if _, ok := RecoverCatchAllFinally(mkTry([]statements.Statement{stUnwitnessed})); ok {
			t.Fatal("unwitnessed integer DIV must fail closed")
		}

		// Non-trapping floating-point DIV must succeed.
		da := values.NewJavaRef(utils.NewRootVariableId(), nil, dblType)
		da.Id.SetName("da")
		db := values.NewJavaRef(utils.NewRootVariableId(), nil, dblType)
		db.Id.SetName("db")
		outDbl := values.NewJavaRef(utils.NewRootVariableId(), nil, dblType)
		outDbl.Id.SetName("rd")
		fdiv := values.NewBinaryExpression(da, db, values.DIV, dblType)
		stFloat := statements.NewAssignStatement(outDbl, fdiv, true)
		stFloat.OriginPC, stFloat.HasOriginPC = 28, true
		if _, ok := RecoverCatchAllFinally(mkTry([]statements.Statement{stFloat})); !ok {
			t.Fatal("expected non-trapping double DIV to recover finally")
		}

		// Non-numeric operand on DIV must fail closed.
		s := values.NewJavaRef(utils.NewRootVariableId(), nil, strType)
		s.Id.SetName("s")
		badDiv := values.NewBinaryExpression(s, db, values.DIV, dblType)
		stBad := statements.NewAssignStatement(outDbl, badDiv, true)
		stBad.OriginPC, stBad.HasOriginPC = 28, true
		if _, ok := RecoverCatchAllFinally(mkTry([]statements.Statement{stBad})); ok {
			t.Fatal("non-numeric DIV operand must fail closed")
		}
	})
}
