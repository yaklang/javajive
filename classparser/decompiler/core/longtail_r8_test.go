package core

import (
	"reflect"
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestFinishSourceLocalTypesPreservesUpperBoundedReflectDecl(t *testing.T) {
	ctx := &class_context.ClassContext{ClassName: "example.ReflectHelper"}
	storeMethod := &OpCode{
		Instr:         InstrInfos[OP_ASTORE_2],
		CurrentOffset: 10,
		stackConsumed: []values.JavaValue{
			values.NewCustomValue(nil, func() types.JavaType { return types.NewJavaClass("java.lang.reflect.Method") }),
		},
	}
	storeField := &OpCode{
		Instr:         InstrInfos[OP_ASTORE_2],
		CurrentOffset: 20,
		stackConsumed: []values.JavaValue{
			values.NewCustomValue(nil, func() types.JavaType { return types.NewJavaClass("java.lang.reflect.Field") }),
		},
	}
	ref := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.lang.reflect.AccessibleObject"))
	ref.WebDeclType = types.NewJavaClass("java.lang.reflect.AccessibleObject")
	local := &sourceLocal{
		web: ActiveSSAWeb{
			ID:                   1,
			InferredDescriptor:   "Ljava/lang/reflect/AccessibleObject;",
			SatisfiesUpperBounds: true,
			UpperClasses:         []string{"java/lang/reflect/AccessibleObject"},
		},
		ref:    ref,
		stores: []*OpCode{storeMethod, storeField},
	}
	d := &Decompiler{
		FunctionContext: ctx,
		opCodes:         []*OpCode{storeMethod, storeField},
		localBindings: &ActiveSSAPlan{
			locals: map[uint16]*sourceLocal{
				10: local,
				20: local,
			},
		},
	}
	if err := d.finishSourceLocalTypes(); err != nil {
		t.Fatalf("finishSourceLocalTypes failed: %v", err)
	}

	gotName, ok := types.RawClassFQN(ref.Type())
	if !ok || gotName != "java.lang.reflect.AccessibleObject" {
		t.Fatalf("ref.Type() = %v, want java.lang.reflect.AccessibleObject", ref.Type())
	}
	if ref.WebDeclType == nil {
		t.Fatal("expected WebDeclType preserved")
	}
	if declName, ok := types.RawClassFQN(ref.WebDeclType); !ok || declName != "java.lang.reflect.AccessibleObject" {
		t.Fatalf("ref.WebDeclType = %v, want java.lang.reflect.AccessibleObject", ref.WebDeclType)
	}
}

func TestImmediateAssertionConcatSnapshotInlining(t *testing.T) {
	assertMember := &values.JavaClassMember{
		Name:        "java/lang/AssertionError",
		Member:      "<init>",
		Description: "(Ljava/lang/Object;)V",
	}
	newFixture := func(snaps []EvaluationSnapshot) (*Decompiler, *OpCode, *values.CustomValue) {
		indy := &OpCode{Instr: InstrInfos[OP_INVOKEDYNAMIC], CurrentOffset: 10, Data: []byte{0, 1, 0, 0}}
		init := &OpCode{Instr: InstrInfos[OP_INVOKESPECIAL], CurrentOffset: 15, Data: []byte{0, 2}}
		athrow := &OpCode{Instr: InstrInfos[OP_ATHROW], CurrentOffset: 18}
		indy.Target = []*OpCode{init}
		init.Source = []*OpCode{indy}
		init.Target = []*OpCode{athrow}
		athrow.Source = []*OpCode{init}
		d := &Decompiler{
			opCodes: []*OpCode{indy, init, athrow},
			constantPoolGetter: func(i int) values.JavaValue {
				if i == 2 {
					return assertMember
				}
				return nil
			},
			evaluationSnapshots: map[*OpCode][]EvaluationSnapshot{indy: snaps},
		}
		concatVal := &values.CustomValue{
			Flag:          "concat",
			CapturesKnown: true,
			TypeFunc:      func() types.JavaType { return types.NewJavaClass("java.lang.String") },
		}
		return d, indy, concatVal
	}

	t.Run("inlines single call operand for AssertionError concat", func(t *testing.T) {
		fnType, err := types.ParseMethodDescriptor("()I")
		if err != nil {
			t.Fatal(err)
		}
		recv := values.NewJavaRef(utils.NewRootVariableId().Next(), nil, types.NewJavaClass("example.Span"))
		callArg := values.NewFunctionCallExpression(recv, values.NewJavaClassMember("example/Span", "startPosition", "()I", fnType), fnType.FunctionType())
		d, indy, concatVal := newFixture(nil)
		sim := NewStackSimulation(nil, map[int]*values.JavaRef{}, utils.NewRootVariableId().Next())
		args, err := d.snapshotDynamicOperands(indy, sim, []values.JavaValue{callArg}, []types.JavaType{types.NewJavaPrimer(types.JavaInteger)})
		if err != nil {
			t.Fatalf("snapshotDynamicOperands failed: %v", err)
		}
		ref := args[0].(*values.JavaRef)
		got := d.snapshotDynamicResult(indy, sim, concatVal)
		if got != concatVal {
			t.Fatalf("expected concat expression returned inline, got %T", got)
		}
		if len(d.evaluationSnapshots[indy]) != 0 {
			t.Fatalf("expected evaluation snapshots cleared after inlining")
		}
		rendered := t18RenderOperand(ref, &class_context.ClassContext{ClassName: "example.Span"})
		if !strings.Contains(rendered, "startPosition()") {
			t.Fatalf("t18RenderOperand = %q, want call expression", rendered)
		}
	})

	t.Run("rejects primitive expected-type mismatch", func(t *testing.T) {
		intLit := values.NewJavaLiteral(1, types.NewJavaPrimer(types.JavaInteger))
		ref := values.NewJavaRef(utils.NewRootVariableId(), intLit, types.NewJavaPrimer(types.JavaBoolean))
		d, indy, concatVal := newFixture([]EvaluationSnapshot{{
			Ref:          ref,
			Value:        intLit,
			ExpectedType: types.NewJavaPrimer(types.JavaBoolean),
			OriginPC:     10,
			Operand:      true,
		}})
		if d.canInlineImmediateAssertionConcat(indy, concatVal) {
			t.Fatal("must reject int value with boolean ExpectedType")
		}
	})

	t.Run("rejects multiple effectful operands", func(t *testing.T) {
		call1 := &values.FunctionCallExpression{
			ClassName:    "example.Span",
			FunctionName: "first",
			FuncType:     &types.JavaFuncType{ReturnType: types.NewJavaPrimer(types.JavaInteger)},
		}
		call2 := &values.FunctionCallExpression{
			ClassName:    "example.Span",
			FunctionName: "second",
			FuncType:     &types.JavaFuncType{ReturnType: types.NewJavaPrimer(types.JavaInteger)},
		}
		d, indy, concatVal := newFixture([]EvaluationSnapshot{
			{Ref: values.NewJavaRef(utils.NewRootVariableId(), call1, types.NewJavaPrimer(types.JavaInteger)), Value: call1, ExpectedType: types.NewJavaPrimer(types.JavaInteger), OriginPC: 10, Operand: true},
			{Ref: values.NewJavaRef(utils.NewRootVariableId(), call2, types.NewJavaPrimer(types.JavaInteger)), Value: call2, ExpectedType: types.NewJavaPrimer(types.JavaInteger), OriginPC: 10, Operand: true},
		})
		if d.canInlineImmediateAssertionConcat(indy, concatVal) {
			t.Fatal("must reject multi-operand effectful concat snapshots")
		}
	})
}

func TestNodeEdgeReplacementPreservesJmpNodeAndHideNext(t *testing.T) {
	t.Run("ReplaceNext updates JmpNode and HideNext", func(t *testing.T) {
		cond := NewNode(statements.NewConditionStatement(values.NewJavaCompare(values.JavaNull, values.JavaNull), EQ))
		falseBranch := NewNode(statements.NewReturnStatement(nil))
		trueBranch := NewNode(statements.NewReturnStatement(nil))
		replacement := NewNode(statements.NewReturnStatement(nil))
		cond.AddNext(falseBranch)
		cond.AddNext(trueBranch)
		cond.JmpNode = trueBranch
		cond.HideNext = trueBranch

		cond.ReplaceNext(trueBranch, replacement)
		if cond.JmpNode != replacement || cond.HideNext != replacement {
			t.Fatalf("JmpNode=%v HideNext=%v, want %v", cond.JmpNode, cond.HideNext, replacement)
		}
	})

	t.Run("ReplaceNextSliceKeepOrder updates JmpNode and HideNext for single target", func(t *testing.T) {
		cond := NewNode(statements.NewConditionStatement(values.NewJavaCompare(values.JavaNull, values.JavaNull), EQ))
		falseBranch := NewNode(statements.NewReturnStatement(nil))
		trueBranch := NewNode(statements.NewReturnStatement(nil))
		replacement := NewNode(statements.NewReturnStatement(nil))
		cond.AddNext(falseBranch)
		cond.AddNext(trueBranch)
		cond.JmpNode = trueBranch
		cond.HideNext = trueBranch

		cond.ReplaceNextSliceKeepOrder(trueBranch, []*Node{replacement})
		if cond.JmpNode != replacement || cond.HideNext != replacement {
			t.Fatalf("JmpNode=%v HideNext=%v, want %v", cond.JmpNode, cond.HideNext, replacement)
		}
		if len(cond.Next) != 2 || cond.Next[0] != falseBranch || cond.Next[1] != replacement {
			t.Fatalf("unexpected Next order: %v", cond.Next)
		}
	})

	t.Run("ifnonnull keeps branch polarity when both arms fold", func(t *testing.T) {
		// Bytecode model:
		//   aload_0
		//   ifnonnull L_nonnull     (condition: var0 == null; TrueNode -> alloc, FalseNode -> checkcast/read)
		//   invokestatic alloc() -> [Ljava/lang/Object;
		//   dup
		//   astore_1
		//   invokestatic save(Ljava/lang/Object;)V
		//   goto L_ret
		// L_nonnull:
		//   aload_0
		//   invokevirtual example/Holder.get()Ljava/lang/Object;
		//   checkcast [Ljava/lang/Object;
		//   astore_1
		// L_ret:
		//   aload_1
		//   areturn
		mustMethod := func(desc string) types.JavaType {
			t.Helper()
			typ, err := types.ParseMethodDescriptor(desc)
			if err != nil {
				t.Fatalf("ParseMethodDescriptor(%q): %v", desc, err)
			}
			return typ
		}
		cp := map[int]values.JavaValue{
			1: values.NewJavaClassMember("example/Pool", "alloc", "()[Ljava/lang/Object;", mustMethod("()[Ljava/lang/Object;")),
			2: values.NewJavaClassMember("example/Pool", "save", "(Ljava/lang/Object;)V", mustMethod("(Ljava/lang/Object;)V")),
			3: values.NewJavaClassMember("example/Holder", "get", "()Ljava/lang/Object;", mustMethod("()Ljava/lang/Object;")),
			4: values.NewJavaClassValue(types.NewJavaArrayType(types.NewJavaClass("java.lang.Object"))),
		}
		code := []byte{
			OP_ALOAD_0,          // 0
			OP_IFNONNULL, 0, 14, // 1..3 -> target 15
			OP_INVOKESTATIC, 0, 1, // 4..6
			OP_DUP,                // 7
			OP_ASTORE_1,           // 8
			OP_INVOKESTATIC, 0, 2, // 9..11
			OP_GOTO, 0, 11, // 12..14 -> target 23
			OP_ALOAD_0,             // 15
			OP_INVOKEVIRTUAL, 0, 3, // 16..18
			OP_CHECKCAST, 0, 4, // 19..21
			OP_ASTORE_1, // 22
			OP_ALOAD_1,  // 23
			OP_ARETURN,  // 24
		}
		d := NewDecompiler(code, func(i int) values.JavaValue { return cp[i] })
		d.FunctionContext = &class_context.ClassContext{
			ClassName:         "example.Pool",
			FunctionName:      "fetch",
			IsStatic:          true,
			CurrentMethodDesc: "(Lexample/Holder;)[Ljava/lang/Object;",
		}
		d.FunctionType = &types.JavaFuncType{
			ParamTypes: []types.JavaType{types.NewJavaClass("example.Holder")},
			ReturnType: types.NewJavaArrayType(types.NewJavaClass("java.lang.Object")),
		}
		if err := d.ParseSourceCode(); err != nil {
			t.Fatalf("ParseSourceCode failed: %v", err)
		}
		var condNode *Node
		_ = WalkGraph[*Node](d.RootNode, func(n *Node) ([]*Node, error) {
			if _, ok := n.Statement.(*statements.ConditionStatement); ok && condNode == nil {
				condNode = n
			}
			return n.Next, nil
		})
		if condNode == nil || condNode.TrueNode == nil || condNode.FalseNode == nil {
			t.Fatalf("expected ConditionStatement with wired TrueNode/FalseNode")
		}
		trueText := condNode.TrueNode().Statement.String(d.FunctionContext)
		falseText := condNode.FalseNode().Statement.String(d.FunctionContext)
		if !strings.Contains(trueText, "save(") {
			t.Fatalf("TrueNode (var0 == null) inverted: got %q, want save(...)", trueText)
		}
		if !strings.Contains(falseText, ".get()") {
			t.Fatalf("FalseNode (var0 != null) inverted: got %q, want .get()", falseText)
		}
	})
}

func TestPendingStackMergeSlotMaterializesOnDupAndRefinesNullSeed(t *testing.T) {
	t.Run("null-seeded stack phi refines from Object to concrete arm type", func(t *testing.T) {
		d := &Decompiler{
			stackPhiSources: map[*values.SlotValue]*OpCode{},
			FunctionContext: &class_context.ClassContext{SiblingSuperTypes: phiTypeHierarchy},
		}
		seed := phiTypeSlot(d, values.JavaNull, phiTypeLeaf("phi.Left"))
		ref := values.NewJavaRef(utils.NewRootVariableId(), seed, types.NewJavaClass("java.lang.Object"))
		op := &OpCode{CurrentOffset: 40, Instr: &Instruction{OpCode: OP_DUP}}
		ref.MarkOriginalStackMaterialization(40, OP_DUP, seed)
		d.opcodeIdToRef = map[*OpCode][][2]any{op: {{ref, true}}}
		d.dupConvertedRefValue = map[*OpCode][]values.JavaValue{op: {seed}}

		d.refineClosedStackPhiDefinitions()
		if got, ok := types.RawClassFQN(ref.Type()); !ok || got != "phi.Left" {
			t.Fatalf("refined ref.Type() = %v, want phi.Left", ref.Type())
		}
	})

	t.Run("ternary new allocation before dup; astore; aastore evaluates once", func(t *testing.T) {
		// Bytecode model:
		//   aload_0; iconst_0;
		//   iload_1; ifeq L_base
		//   new phi/Left; dup; invokespecial phi/Left.<init>()V; goto L_join
		// L_base:
		//   new phi/Base; dup; invokespecial phi/Base.<init>()V
		// L_join:
		//   dup; astore_2; aastore; aload_2; areturn
		voidFn, err := types.ParseMethodDescriptor("()V")
		if err != nil {
			t.Fatal(err)
		}
		cp := map[int]values.JavaValue{
			1: values.NewJavaClassValue(types.NewJavaClass("phi.Left")),
			2: values.NewJavaClassMember("phi/Left", "<init>", "()V", voidFn),
			3: values.NewJavaClassValue(types.NewJavaClass("phi.Base")),
			4: values.NewJavaClassMember("phi/Base", "<init>", "()V", voidFn),
		}
		code := []byte{
			OP_ALOAD_0,     // 0
			OP_ICONST_0,    // 1
			OP_ILOAD_1,     // 2
			OP_IFEQ, 0, 13, // 3..5 -> target 16
			OP_NEW, 0, 1, // 6..8
			OP_DUP,                 // 9
			OP_INVOKESPECIAL, 0, 2, // 10..12
			OP_GOTO, 0, 10, // 13..15 -> target 23
			OP_NEW, 0, 3, // 16..18
			OP_DUP,                 // 19
			OP_INVOKESPECIAL, 0, 4, // 20..22
			OP_DUP,      // 23 (merge point!)
			OP_ASTORE_2, // 24
			OP_AASTORE,  // 25
			OP_ALOAD_2,  // 26
			OP_ARETURN,  // 27
		}
		d := NewDecompiler(code, func(i int) values.JavaValue { return cp[i] })
		d.FunctionContext = &class_context.ClassContext{
			ClassName:         "phi.Holder",
			FunctionName:      "ensure",
			IsStatic:          true,
			CurrentMethodDesc: "([Lphi/Base;Z)Lphi/Base;",
			SiblingSuperTypes: phiTypeHierarchy,
		}
		d.FunctionType = &types.JavaFuncType{
			ParamTypes: []types.JavaType{
				types.NewJavaArrayType(types.NewJavaClass("phi.Base")),
				types.NewJavaPrimer(types.JavaBoolean),
			},
			ReturnType: types.NewJavaClass("phi.Base"),
		}
		if err := d.ParseSourceCode(); err != nil {
			t.Fatalf("ParseSourceCode failed: %v", err)
		}
		ternaryCount := 0
		var rendered []string
		_ = WalkGraph[*Node](d.RootNode, func(n *Node) ([]*Node, error) {
			if n.Statement != nil {
				txt := n.Statement.String(d.FunctionContext)
				rendered = append(rendered, txt)
				if strings.Contains(txt, "new Left()") {
					ternaryCount++
				}
			}
			return n.Next, nil
		})
		if ternaryCount != 1 {
			t.Fatalf("expected single evaluation of ternary allocation, found %d occurrences in:\n%s",
				ternaryCount, strings.Join(rendered, "\n"))
		}
		// Ensure the materialized temporary ref was widened to phi.Base.
		var declType types.JavaType
		_ = WalkGraph[*Node](d.RootNode, func(n *Node) ([]*Node, error) {
			if as, ok := n.Statement.(*statements.AssignStatement); ok && as.IsFirst {
				if strings.Contains(as.String(d.FunctionContext), "new Left()") {
					declType = as.LeftValue.Type()
				}
			}
			return n.Next, nil
		})
		if declType == nil || !reflect.DeepEqual(declType.RawType(), types.NewJavaClass("phi.Base").RawType()) {
			t.Fatalf("materialized temp decl type = %v, want phi.Base (statements: %s)", declType, strings.Join(rendered, "\n"))
		}
	})
}
