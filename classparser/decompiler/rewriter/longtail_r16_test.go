package rewriter

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestRestoreInvertedOuterTryPositiveAndNegative(t *testing.T) {
	newCall := func(pc int, className string) *values.NewExpression {
		ctor := &values.FunctionCallExpression{
			Kind:         values.InvokeSpecial,
			ClassName:    className,
			FunctionName: "<init>",
			Descriptor:   "(Ljava/lang/String;)V",
			Arguments:    []values.JavaValue{values.NewJavaLiteral("x", types.NewJavaClass("java.lang.String"))},
			HasOriginPC:  true,
			OriginPC:     pc + 2,
		}
		ne := values.NewNewExpression(types.NewJavaClass(className))
		ne.HasOriginPC = true
		ne.OriginPC = pc
		ne.ConstructorCall = ctor
		return ne
	}

	buildTree := func() (*statements.TryCatchStatement, map[int]int) {
		vOuter := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.net.URL"))
		vInner := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.net.URL"))
		vRes := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.lang.String"))

		// Outer (row 1: [6, 14) -> 31, MalformedURLException) wraps nested
		// (row 2: [17, 48) -> 53, MalformedURLException) whose protected range
		// also covers outer's catch handler [31, 48).
		condCall := &values.FunctionCallExpression{
			IsStatic:     true,
			Kind:         values.InvokeStatic,
			ClassName:    "example.Check",
			FunctionName: "valid",
			Descriptor:   "()Z",
			HasOriginPC:  true,
			OriginPC:     60,
		}
		condView := values.NarrowBooleanStackWord(values.NewSlotValue(condCall, types.NewJavaPrimer(types.JavaBoolean)))
		nested := &statements.TryCatchStatement{
			TryBody: []statements.Statement{
				&statements.ReturnStatement{JavaValue: layerTestCall(20)},
			},
			Exception: []*values.JavaRef{layerTestRef("java.net.MalformedURLException")},
			CatchBodies: [][]statements.Statement{{
				&statements.IfStatement{
					Condition: condView,
					IfBody:    []statements.Statement{statements.NewAssignStatement(vRes, values.NewJavaLiteral("a", types.NewJavaClass("java.lang.String")), false)},
					ElseBody:  []statements.Statement{statements.NewAssignStatement(vRes, values.NewJavaLiteral("", types.NewJavaClass("java.lang.String")), false)},
				},
				&statements.ReturnStatement{JavaValue: vRes},
			}},
			Handlers: []statements.CatchHandler{{EntryPC: 53, ProtectedRanges: [][2]int{{17, 48}}}},
		}
		outer := &statements.TryCatchStatement{
			TryBody: []statements.Statement{
				statements.NewSourceAssignmentForward(statements.NewAssignStatement(vOuter, newCall(6, "java.net.URL"), true)),
				statements.NewSourceAnchorStatement(),
				nested,
			},
			Exception: []*values.JavaRef{layerTestRef("java.net.MalformedURLException")},
			CatchBodies: [][]statements.Statement{{
				statements.NewSourceAssignmentForward(statements.NewAssignStatement(vInner, newCall(33, "java.net.URL"), true)),
				&statements.ReturnStatement{JavaValue: layerTestCall(45)},
			}},
			Handlers: []statements.CatchHandler{{EntryPC: 31, ProtectedRanges: [][2]int{{6, 14}}}},
		}
		return outer, map[int]int{31: 33}
	}

	t.Run("positive_d8_shadowed_outer", func(t *testing.T) {
		outer, entryNext := buildTree()
		inv, ok := restoreInvertedOuterTry(outer, entryNext)
		if !ok {
			t.Fatal("expected restoreInvertedOuterTry to invert D8 shadowed-outer try/catch")
		}
		if len(inv.Handlers) != 1 || inv.Handlers[0].EntryPC != 53 {
			t.Fatalf("outer handler EntryPC = %+v, want 53", inv.Handlers)
		}
		if len(inv.TryBody) != 2 {
			t.Fatalf("inverted TryBody len = %d, want 2", len(inv.TryBody))
		}
		inner, ok := inv.TryBody[0].(*statements.TryCatchStatement)
		if !ok || len(inner.Handlers) != 1 || inner.Handlers[0].EntryPC != 31 {
			t.Fatalf("expected inner try with EntryPC 31 at TryBody[0], got %T", inv.TryBody[0])
		}
		if len(inner.TryBody) != 2 {
			t.Fatalf("inner TryBody len = %d, want 2 (prefix statements)", len(inner.TryBody))
		}
	})

	for _, variant := range []string{"overlapping_ranges", "unshadowed_outer", "non_terminating_catch", "inert_outer_catch", "nested_catch_in_outer_range"} {
		t.Run("negative_"+variant, func(t *testing.T) {
			outer, entryNext := buildTree()
			nested := outer.TryBody[2].(*statements.TryCatchStatement)
			switch variant {
			case "overlapping_ranges":
				nested.Handlers[0].ProtectedRanges = [][2]int{{10, 48}}
			case "unshadowed_outer":
				nested.Exception[0] = layerTestRef("java.lang.Exception")
			case "non_terminating_catch":
				outer.CatchBodies[0] = outer.CatchBodies[0][:1]
			case "inert_outer_catch":
				outer.CatchBodies[0] = []statements.Statement{&statements.ReturnStatement{JavaValue: values.JavaNull}}
			case "nested_catch_in_outer_range":
				nested.CatchBodies[0] = []statements.Statement{&statements.ReturnStatement{JavaValue: layerTestCall(8)}}
			}
			if _, ok := restoreInvertedOuterTry(outer, entryNext); ok {
				t.Fatalf("variant %s unexpectedly accepted inversion", variant)
			}
		})
	}

	// Ensure entryNext inert bridge works when outer handler entry PC sits just before nested range.
	t.Run("inert_entry_bridge", func(t *testing.T) {
		outer, _ := buildTree()
		nested := outer.TryBody[2].(*statements.TryCatchStatement)
		nested.Handlers[0].ProtectedRanges = [][2]int{{17, 30}, {33, 48}}
		entry := &core.OpCode{Instr: &core.Instruction{OpCode: core.OP_ASTORE}, CurrentOffset: 31}
		next := &core.OpCode{Instr: &core.Instruction{OpCode: core.OP_NOP}, CurrentOffset: 33}
		m := &RewriteManager{originalHandlers: []core.HandlerRange{{HandlerPc: 31}}}
		m.SetHandlerEntryInstructions(&core.SemanticCFG{Nodes: []*core.OpCode{entry, next}})
		if _, ok := restoreInvertedOuterTry(outer, m.handlerEntryNext); !ok {
			t.Fatal("expected inert ASTORE entry bridge to satisfy restoreInvertedOuterTry")
		}
		if _, ok := restoreInvertedOuterTry(outer, nil); ok {
			t.Fatal("expected missing entryNext bridge to fail closed")
		}
	})
}
