package values

import (
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestLongtailR27ErasedFactoryAssignmentViewAndFoldedReceiverChain(t *testing.T) {
	meta := map[string]callbinding.Class{
		"demo/PairBox": {
			Name:            "demo/PairBox",
			Signature:       "<K:Ljava/lang/Object;V:Ljava/lang/Object;>Ljava/lang/Object;",
			Public:          true,
			Parents:         []string{"java/lang/Object"},
			ParentsComplete: true,
			MembersComplete: true,
			Methods: []callbinding.Method{
				{
					Name:      "wrapErased",
					Desc:      "(Ljava/lang/Object;)Ldemo/PairBox;",
					Signature: "<K:Ljava/lang/Object;V:Ljava/lang/Object;>(Ljava/lang/Object;)Ldemo/PairBox<TK;TV;>;",
					Public:    true,
					Static:    true,
					Generic:   true,
				},
			},
		},
		"demo/Outer$Slot": {
			Name:            "demo/Outer$Slot",
			Signature:       "<T:Ljava/lang/Object;>Ljava/lang/Object;",
			Public:          true,
			Parents:         []string{"java/lang/Object"},
			ParentsComplete: true,
			MembersComplete: true,
			Methods: []callbinding.Method{
				{
					Name:      "create",
					Desc:      "()Ldemo/Outer$Slot;",
					Signature: "<T:Ljava/lang/Object;>()Ldemo/Outer$Slot<TT;>;",
					Public:    true,
					Static:    true,
					Generic:   true,
				},
				{
					Name:      "withLabel",
					Desc:      "(Ljava/lang/String;)Ldemo/Outer$Slot;",
					Signature: "(Ljava/lang/String;)Ldemo/Outer$Slot<TT;>;",
					Public:    true,
					Generic:   true,
				},
			},
		},
	}

	makeCtx := func(retained bool) *class_context.ClassContext {
		return &class_context.ClassContext{
			RetainUnprovedSource: retained,
			InvocationMetadata: func(n string) (callbinding.Class, bool) {
				c, ok := meta[n]
				return c, ok
			},
		}
	}

	// 1. ErasedFactoryAssignmentView admits static generic factory calls with erased
	// Object arguments under RetainUnprovedSource, while leaving strict Precision unchanged.
	targetType := types.NewParameterizedType("demo.PairBox", []types.JavaType{
		types.NewJavaClass("java.lang.String"),
		types.NewJavaClass("java.lang.Integer"),
	})
	erasedArg := NewJavaLiteral("payload", types.NewJavaClass("java.lang.Object"))
	factoryCall := &FunctionCallExpression{
		ClassName:    "demo.PairBox",
		FunctionName: "wrapErased",
		Descriptor:   "(Ljava/lang/Object;)Ldemo/PairBox;",
		Kind:         InvokeStatic,
		IsStatic:     true,
		Arguments:    []JavaValue{erasedArg},
		OriginPC:     16,
		HasOriginPC:  true,
	}
	if got := ErasedFactoryAssignmentView(factoryCall, targetType, makeCtx(false)); got != factoryCall {
		t.Fatalf("Precision mode must not add erased factory cast for non-zero-arg call, got %#v", got)
	}
	retCtx := makeCtx(true)
	viewed := ErasedFactoryAssignmentView(factoryCall, targetType, retCtx)
	cast, ok := viewed.(*CastExpression)
	if !ok || cast == nil || !cast.Binding || cast.TargetType == nil || !strings.HasSuffix(cast.TargetType.String(retCtx), "PairBox") {
		t.Fatalf("RetainUnprovedSource mode expected binding CastExpression to raw PairBox, got %#v", viewed)
	}

	// 2. Fluent chain rooted at a folded local JavaRef (`tmp = Outer$Slot.create(); tmp.withLabel("x")`)
	// with '$' vs '.' inner-class target `demo.Outer.Slot<String>` recovers raw view under RetainUnprovedSource.
	createCall := &FunctionCallExpression{
		ClassName:    "demo.Outer$Slot",
		FunctionName: "create",
		Descriptor:   "()Ldemo/Outer$Slot;",
		Kind:         InvokeStatic,
		IsStatic:     true,
		OriginPC:     20,
		HasOriginPC:  true,
	}
	foldedRecv := NewJavaRef(utils.NewRootVariableId(), createCall, types.NewJavaClass("demo.Outer.Slot"))
	fluentStep := &FunctionCallExpression{
		Object:       foldedRecv,
		ClassName:    "demo.Outer$Slot",
		FunctionName: "withLabel",
		Descriptor:   "(Ljava/lang/String;)Ldemo/Outer$Slot;",
		Kind:         InvokeVirtual,
		Arguments:    []JavaValue{NewJavaLiteral("tag", types.NewJavaClass("java.lang.String"))},
		OriginPC:     26,
		HasOriginPC:  true,
	}
	innerTarget := types.NewParameterizedType("demo.Outer.Slot", []types.JavaType{
		types.NewJavaClass("java.lang.String"),
	})
	if got := ErasedFactoryAssignmentView(fluentStep, innerTarget, makeCtx(false)); got != fluentStep {
		t.Fatalf("Precision mode must not unwrap JavaRef receiver or fluent arg step, got %#v", got)
	}
	if got := ErasedFactoryAssignmentView(fluentStep, innerTarget, retCtx); got == fluentStep {
		t.Fatal("RetainUnprovedSource expected erased assignment view across JavaRef-folded inner-class fluent chain")
	}
}
