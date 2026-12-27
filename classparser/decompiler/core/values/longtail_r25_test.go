package values

import (
	"fmt"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestLongtailR25PlanErasedResultChainRefusesGenericThrows(t *testing.T) {
	makeCall := func() (*FunctionCallExpression, *JavaRef) {
		recv := NewJavaRef(utils.NewRootVariableId(), nil, types.NewParameterizedType("sample.Holder", []types.JavaType{
			types.NewJavaClass("java.lang.String"),
		}))
		fnArg := NewJavaRef(utils.NewRootVariableId(), nil, types.NewParameterizedType("java.util.function.Function", []types.JavaType{
			types.NewJavaClass("java.lang.String"),
			types.NewJavaClass("java.lang.RuntimeException"),
		}))
		call := &FunctionCallExpression{
			Object:       recv,
			ClassName:    "sample.Holder",
			FunctionName: "unwrapOrThrow",
			Descriptor:   "(Ljava/util/function/Function;)Ljava/lang/Object;",
			Kind:         InvokeVirtual,
			Arguments:    []JavaValue{fnArg},
			OriginPC:     12,
			HasOriginPC:  true,
		}
		return call, fnArg
	}

	buildCtx := func(methodSig string) *class_context.ClassContext {
		meta := map[string]callbinding.Class{
			"sample/Holder": {
				Name:            "sample/Holder",
				Signature:       "<T:Ljava/lang/Object;>Ljava/lang/Object;",
				Public:          true,
				ParentsComplete: true,
				MembersComplete: true,
				Methods: []callbinding.Method{
					{
						Name:      "unwrapOrThrow",
						Desc:      "(Ljava/util/function/Function;)Ljava/lang/Object;",
						Signature: methodSig,
						Public:    true,
						Generic:   true,
					},
				},
			},
		}
		return &class_context.ClassContext{
			InvocationMetadata: func(n string) (callbinding.Class, bool) {
				c, ok := meta[n]
				return c, ok
			},
		}
	}

	// Non-fixed generic `throws ^TE;` would erase to `throws Throwable` on a raw receiver.
	genericThrowsCall, _ := makeCall()
	if planned, ok := genericThrowsCall.PlanErasedResultChain(
		buildCtx("<E:Ljava/lang/Throwable;>(Ljava/util/function/Function<Ljava/lang/String;TE;>;)TT;^TE;"),
		"Ljava/lang/Object;",
	); ok || planned != nil {
		t.Fatalf("expected generic throws ^TE; to refuse raw tuple erasure, got ok=%v planned=%v", ok, planned)
	}

	// Fixed `throws ^Ljava/io/IOException;` or no throws remains eligible.
	fixedThrowsCall, _ := makeCall()
	if planned, ok := fixedThrowsCall.PlanErasedResultChain(
		buildCtx("(Ljava/util/function/Function<Ljava/lang/String;Ljava/lang/RuntimeException;>;)TT;^Ljava/io/IOException;"),
		"Ljava/lang/Object;",
	); !ok || planned == nil || !planned.bindingPlanned {
		t.Fatalf("expected fixed throws call to allow raw tuple erasure, got ok=%v planned=%v", ok, planned)
	}
}

func TestLongtailR25RetainedFluentBuilderChainAndStaticFieldType(t *testing.T) {
	classes := map[string]callbinding.Class{
		"sample/PairStream": {
			Name:            "sample/PairStream",
			Signature:       "<K:Ljava/lang/Object;V:Ljava/lang/Object;>Ljava/lang/Object;",
			Public:          true,
			ParentsComplete: true,
			MembersComplete: true,
			Methods: []callbinding.Method{
				{
					Name:      "builder",
					Desc:      "()Lsample/PairBuilder;",
					Signature: "<K:Ljava/lang/Object;V:Ljava/lang/Object;>()Lsample/PairBuilder<TK;TV;>;",
					Public:    true,
					Static:    true,
					Generic:   true,
				},
				{
					Name:      "toMap",
					Desc:      "()Ljava/util/Map;",
					Signature: "()Ljava/util/Map<TK;TV;>;",
					Public:    true,
					Generic:   true,
				},
			},
		},
		"sample/PairBuilder": {
			Name:            "sample/PairBuilder",
			Signature:       "<K:Ljava/lang/Object;V:Ljava/lang/Object;>Ljava/lang/Object;",
			Public:          true,
			ParentsComplete: true,
			MembersComplete: true,
			Methods: []callbinding.Method{
				{
					Name:      "add",
					Desc:      "(Ljava/lang/Object;Ljava/lang/Object;)Lsample/PairBuilder;",
					Signature: "(TK;TV;)Lsample/PairBuilder<TK;TV;>;",
					Public:    true,
					Generic:   true,
				},
				{
					Name:      "addGeneric",
					Desc:      "(Ljava/lang/Object;Ljava/lang/Object;)Lsample/PairBuilder;",
					Signature: "<U:Ljava/lang/Object;>(TU;TV;)Lsample/PairBuilder<TK;TV;>;",
					Public:    true,
					Generic:   true,
				},
				{
					Name:      "build",
					Desc:      "()Lsample/PairStream;",
					Signature: "()Lsample/PairStream<TK;TV;>;",
					Public:    true,
					Generic:   true,
				},
			},
		},
	}

	makeCtx := func(retained bool) *class_context.ClassContext {
		return &class_context.ClassContext{
			ClassName:            "sample.Owner",
			RetainUnprovedSource: retained,
			FieldSignatures: map[string]string{
				"TABLE":   "Ljava/util/Map<Ljava/util/List<*>;Ljava/lang/String;>;",
				"ILLEGAL": "Ljava/util/Map<TK;Ljava/lang/String;>;",
			},
			InvocationMetadata: func(n string) (callbinding.Class, bool) {
				c, ok := classes[n]
				return c, ok
			},
		}
	}

	staticField := NewJavaClassMember("sample.Owner", "TABLE", "Ljava/util/Map;", types.NewJavaClass("java.util.Map"))
	if got := SourceFieldType(makeCtx(false), staticField); got != nil {
		t.Fatalf("Precision mode must keep static SourceFieldType nil, got %v", got)
	}
	recoveredFieldType := SourceFieldType(makeCtx(true), staticField)
	if pt, ok := types.AsParameterizedType(recoveredFieldType); !ok || pt == nil || pt.RawClassName != "java.util.Map" || len(pt.TypeArgs) != 2 {
		t.Fatalf("unexpected static SourceFieldType under RetainUnprovedSource: %v", recoveredFieldType)
	}
	illegalField := NewJavaClassMember("sample.Owner", "ILLEGAL", "Ljava/util/Map;", types.NewJavaClass("java.util.Map"))
	if got := SourceFieldType(makeCtx(true), illegalField); got != nil {
		t.Fatalf("static field signature mentioning type variable must fail closed, got %v", got)
	}

	// Build a 45-step fluent builder chain (> 32 default budget): PairStream.builder().add(...)x45.build().toMap()
	var chain JavaValue = &FunctionCallExpression{
		ClassName:    "sample.PairStream",
		FunctionName: "builder",
		Descriptor:   "()Lsample/PairBuilder;",
		IsStatic:     true,
		Kind:         InvokeStatic,
		OriginPC:     1,
		HasOriginPC:  true,
	}
	for i := 0; i < 45; i++ {
		kArg := NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.util.List"))
		vArg := NewJavaLiteral(fmt.Sprintf("v%d", i), types.NewJavaClass("java.lang.String"))
		chain = &FunctionCallExpression{
			Object:       chain,
			ClassName:    "sample.PairBuilder",
			FunctionName: "add",
			Descriptor:   "(Ljava/lang/Object;Ljava/lang/Object;)Lsample/PairBuilder;",
			Kind:         InvokeVirtual,
			Arguments:    []JavaValue{kArg, vArg},
			OriginPC:     2 + i,
			HasOriginPC:  true,
		}
	}
	built := &FunctionCallExpression{
		Object:       chain,
		ClassName:    "sample.PairBuilder",
		FunctionName: "build",
		Descriptor:   "()Lsample/PairStream;",
		Kind:         InvokeVirtual,
		OriginPC:     60,
		HasOriginPC:  true,
	}
	root := &FunctionCallExpression{
		Object:       built,
		ClassName:    "sample.PairStream",
		FunctionName: "toMap",
		Descriptor:   "()Ljava/util/Map;",
		Kind:         InvokeVirtual,
		OriginPC:     64,
		HasOriginPC:  true,
	}

	if out := ErasedFactoryAssignmentView(root, recoveredFieldType, makeCtx(false)); out != root {
		t.Fatalf("Precision mode must not erase fluent argument chains, got %T", out)
	}
	out := ErasedFactoryAssignmentView(root, recoveredFieldType, makeCtx(true))
	cast, ok := out.(*CastExpression)
	if !ok || !cast.Binding || bindingType(cast.TargetType) != "Ljava/util/Map;" {
		t.Fatalf("expected raw Map binding cast on 45-step fluent builder chain, got %T (%v)", out, out)
	}

	// Negative case: intermediate step introducing its own method type parameter `<U>` must decline.
	badStep := &FunctionCallExpression{
		Object: &FunctionCallExpression{
			ClassName:    "sample.PairStream",
			FunctionName: "builder",
			Descriptor:   "()Lsample/PairBuilder;",
			IsStatic:     true,
			Kind:         InvokeStatic,
			OriginPC:     1,
			HasOriginPC:  true,
		},
		ClassName:    "sample.PairBuilder",
		FunctionName: "addGeneric",
		Descriptor:   "(Ljava/lang/Object;Ljava/lang/Object;)Lsample/PairBuilder;",
		Kind:         InvokeVirtual,
		Arguments: []JavaValue{
			NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.lang.Object")),
			NewJavaLiteral("x", types.NewJavaClass("java.lang.String")),
		},
		OriginPC:    5,
		HasOriginPC: true,
	}
	badRoot := &FunctionCallExpression{
		Object: &FunctionCallExpression{
			Object:       badStep,
			ClassName:    "sample.PairBuilder",
			FunctionName: "build",
			Descriptor:   "()Lsample/PairStream;",
			Kind:         InvokeVirtual,
			OriginPC:     9,
			HasOriginPC:  true,
		},
		ClassName:    "sample.PairStream",
		FunctionName: "toMap",
		Descriptor:   "()Ljava/util/Map;",
		Kind:         InvokeVirtual,
		OriginPC:     12,
		HasOriginPC:  true,
	}
	if got := ErasedFactoryAssignmentView(badRoot, recoveredFieldType, makeCtx(true)); got != badRoot {
		t.Fatalf("intermediate step with method type parameters must fail closed, got %v", got)
	}
}

func TestLongtailR25ImplicitLambdaParamVoidReceiverRawBridge(t *testing.T) {
	meta := map[string]callbinding.Class{
		"java/util/function/BiConsumer": {
			Name:            "java/util/function/BiConsumer",
			Signature:       "<T:Ljava/lang/Object;U:Ljava/lang/Object;>Ljava/lang/Object;",
			Public:          true,
			IsInterface:     true,
			ParentsComplete: true,
			MembersComplete: true,
			Methods: []callbinding.Method{
				{
					Name:      "accept",
					Desc:      "(Ljava/lang/Object;Ljava/lang/Object;)V",
					Signature: "(TT;TU;)V",
					Public:    true,
					Generic:   true,
				},
			},
		},
		"java/util/function/Function": {
			Name:            "java/util/function/Function",
			Signature:       "<T:Ljava/lang/Object;R:Ljava/lang/Object;>Ljava/lang/Object;",
			Public:          true,
			IsInterface:     true,
			ParentsComplete: true,
			MembersComplete: true,
			Methods: []callbinding.Method{
				{
					Name:      "apply",
					Desc:      "(Ljava/lang/Object;)Ljava/lang/Object;",
					Signature: "(TT;)TR;",
					Public:    true,
					Generic:   true,
				},
			},
		},
	}

	paramID := utils.NewRootVariableId()
	paramRef := NewJavaRef(paramID, nil, types.NewJavaClass("java.util.function.BiConsumer"))
	objArg1 := NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.lang.Object"))
	objArg2 := NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.lang.Object"))
	acceptCall := &FunctionCallExpression{
		Object:       paramRef,
		ClassName:    "java.util.function.BiConsumer",
		FunctionName: "accept",
		Descriptor:   "(Ljava/lang/Object;Ljava/lang/Object;)V",
		Kind:         InvokeInterface,
		Arguments:    []JavaValue{objArg1, objArg2},
	}

	makeCtx := func(retained, implicit bool) *class_context.ClassContext {
		var ids map[*utils.VariableId]bool
		if implicit {
			ids = map[*utils.VariableId]bool{paramID: true}
		}
		return &class_context.ClassContext{
			RetainUnprovedSource:   retained,
			ImplicitLambdaParamIDs: ids,
			InvocationMetadata: func(n string) (callbinding.Class, bool) {
				c, ok := meta[n]
				return c, ok
			},
		}
	}

	if got := acceptCall.retainedErasedObjectArgReceiverRawCast(makeCtx(true, true)); got != "java.util.function.BiConsumer" {
		t.Fatalf("expected raw BiConsumer cast for implicit lambda param void call, got %q", got)
	}
	if got := acceptCall.retainedErasedObjectArgReceiverRawCast(makeCtx(false, true)); got != "" {
		t.Fatalf("Precision mode must remain invariant, got %q", got)
	}
	if got := acceptCall.retainedErasedObjectArgReceiverRawCast(makeCtx(true, false)); got != "" {
		t.Fatalf("non-implicit raw receiver must not trigger implicit lambda bridge, got %q", got)
	}

	// Non-void call on implicit lambda parameter (`Function.apply`) must NOT erase receiver,
	// preserving inferred return type.
	fnID := utils.NewRootVariableId()
	fnRef := NewJavaRef(fnID, nil, types.NewJavaClass("java.util.function.Function"))
	applyCall := &FunctionCallExpression{
		Object:       fnRef,
		ClassName:    "java.util.function.Function",
		FunctionName: "apply",
		Descriptor:   "(Ljava/lang/Object;)Ljava/lang/Object;",
		Kind:         InvokeInterface,
		Arguments:    []JavaValue{objArg1},
	}
	fnCtx := makeCtx(true, false)
	fnCtx.ImplicitLambdaParamIDs = map[*utils.VariableId]bool{fnID: true}
	if got := applyCall.retainedErasedObjectArgReceiverRawCast(fnCtx); got != "" {
		t.Fatalf("non-void implicit lambda call must not raw-erase receiver, got %q", got)
	}
}

func TestLongtailR25ExactMethodCountIndex(t *testing.T) {
	methods := make([]callbinding.Method, 0, 40)
	for i := 0; i < 38; i++ {
		methods = append(methods, callbinding.Method{
			Name: fmt.Sprintf("op%d", i),
			Desc: "(I)I",
		})
	}
	methods = append(methods,
		callbinding.Method{Name: "dup", Desc: "()Ljava/lang/Object;"},
		callbinding.Method{Name: "dup", Desc: "()Ljava/lang/Object;", Bridge: true},
	)
	cls := callbinding.Class{Name: "sample/NativeBridge", Methods: methods}
	cls.IndexMethods()
	if got := cls.ExactMethodCount("op17", "(I)I"); got != 1 {
		t.Fatalf("ExactMethodCount(op17) = %d, want 1", got)
	}
	if got := cls.ExactMethodCount("dup", "()Ljava/lang/Object;"); got != 2 {
		t.Fatalf("ExactMethodCount(dup) = %d, want 2", got)
	}
	if got := cls.ExactMethodCount("missing", "()V"); got != 0 {
		t.Fatalf("ExactMethodCount(missing) = %d, want 0", got)
	}
}
