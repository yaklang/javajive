package values

import (
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestLongtailR22SourceGenericInvocationBoundNotCloned(t *testing.T) {
	meta := map[string]callbinding.Class{
		"java/util/Optional": {
			Name:            "java/util/Optional",
			Public:          true,
			MembersComplete: true,
			ParentsComplete: true,
			Parents:         []string{"java/lang/Object"},
			Signature:       "<T:Ljava/lang/Object;>Ljava/lang/Object;",
			Methods: []callbinding.Method{
				{
					Name:      "orElseThrow",
					Desc:      "(Ljava/util/function/Supplier;)Ljava/lang/Object;",
					Signature: "<X:Ljava/lang/Throwable;>(Ljava/util/function/Supplier<+TX;>;)TT;^TX;",
					Public:    true,
					Generic:   true,
				},
			},
		},
		"demo/Holder": {
			Name:            "demo/Holder",
			Public:          true,
			MembersComplete: true,
			ParentsComplete: true,
			Parents:         []string{"java/lang/Object"},
			Signature:       "<K:Ljava/lang/Object;V:Ljava/lang/Object;>Ljava/lang/Object;",
			Methods: []callbinding.Method{
				{
					Name:      "keys",
					Desc:      "()Ldemo/KeySet;",
					Signature: "()Ldemo/KeySet<TK;>;",
					Public:    true,
					Generic:   true,
				},
			},
		},
		"demo/KeySet": {
			Name:            "demo/KeySet",
			Public:          true,
			MembersComplete: true,
			ParentsComplete: true,
			Parents:         []string{"java/lang/Object"},
			Signature:       "<E:Ljava/lang/Object;>Ljava/lang/Object;",
		},
		"java/util/function/Supplier": {
			Name:            "java/util/function/Supplier",
			Public:          true,
			IsInterface:     true,
			MembersComplete: true,
			ParentsComplete: true,
			Parents:         []string{"java/lang/Object"},
		},
		"java/lang/Object": {
			Name:            "java/lang/Object",
			Public:          true,
			MembersComplete: true,
			ParentsComplete: true,
		},
	}

	optRef := NewJavaRef(utils.NewRootVariableId(), nil, types.NewParameterizedType("java.util.Optional", []types.JavaType{types.NewJavaClass("demo.Holder")}))
	optRef.Id.SetName("opt")
	supRef := NewJavaRef(utils.NewRootVariableId(), nil, types.NewParameterizedType("java.util.function.Supplier", []types.JavaType{types.NewJavaClass("java.lang.RuntimeException")}))
	supRef.Id.SetName("sup")

	boundCall := &FunctionCallExpression{
		ClassName:    "java.util.Optional",
		FunctionName: "orElseThrow",
		Descriptor:   "(Ljava/util/function/Supplier;)Ljava/lang/Object;",
		Kind:         InvokeVirtual,
		Object:       optRef,
		Arguments:    []JavaValue{supRef},
		HasOriginPC:  true,
		OriginPC:     10,
	}
	castRecv := &CastExpression{Value: boundCall, TargetType: types.NewJavaClass("demo.Holder"), OriginPC: 13}
	outerCall := &FunctionCallExpression{
		ClassName:    "demo.Holder",
		FunctionName: "keys",
		Descriptor:   "()Ldemo/KeySet;",
		Kind:         InvokeVirtual,
		Object:       castRecv,
		HasOriginPC:  true,
		OriginPC:     16,
	}

	ctx := &class_context.ClassContext{
		ClassName: "demo.Caller",
		InvocationMetadata: func(name string) (callbinding.Class, bool) {
			c, ok := meta[name]
			return c, ok
		},
		SiblingClassSig: func(name string) (string, map[string]string, bool) {
			c, ok := meta[name]
			if !ok {
				return "", nil, false
			}
			ms := map[string]string{}
			for _, m := range c.Methods {
				ms[class_context.MethodDescKey(m.Name, m.Desc)] = m.Signature
			}
			return c.Signature, ms, true
		},
		SourceGenericInvocationBound: func(v any) bool { return v == boundCall },
	}

	if planned, ok := boundCall.PlanErasedResultChain(ctx, "Ljava/lang/Object;"); ok || planned != nil {
		t.Fatalf("PlanErasedResultChain must not clone a SourceGenericInvocationBound call")
	}
	// Outer chain planning must retain the exact boundCall pointer inside its receiver cast.
	if planned, ok := outerCall.PlanErasedResultChain(ctx, "Ldemo/KeySet;"); ok && planned != nil {
		var foundOriginal bool
		var walk func(JavaValue)
		walk = func(v JavaValue) {
			if v == boundCall {
				foundOriginal = true
				return
			}
			if ce, ok := v.(*CastExpression); ok && ce != nil {
				walk(ce.Value)
			}
		}
		walk(planned.Object)
		if !foundOriginal {
			t.Fatalf("outer PlanErasedResultChain replaced boundCall pointer with a clone")
		}
	}
}

func TestLongtailR22RetainedErasedParamAndFixedObjectSubtypeBridge(t *testing.T) {
	ctxRetain := &class_context.ClassContext{ClassName: "demo.Caller", RetainUnprovedSource: true, TypeParams: []string{"V", "U"}}
	ctxStrict := &class_context.ClassContext{ClassName: "demo.Caller", RetainUnprovedSource: false, TypeParams: []string{"V", "U"}}

	obj := types.NewJavaClass("java.lang.Object")
	voidCls := types.NewJavaClass("java.lang.Void")
	strCls := types.NewJavaClass("java.lang.String")

	// Partially-erased BiFunction<Object, Void, Object> -> BiFunction<V, Void, U>
	partialArg := NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.util.function.BiFunction"))
	partialArg.Id.SetName("fn")
	partialArg.WebDeclType = types.NewParameterizedType("java.util.function.BiFunction", []types.JavaType{obj, voidCls, obj})
	formalBiFn := types.NewParameterizedType("java.util.function.BiFunction", []types.JavaType{
		types.NewJavaTypeVariable("V"),
		voidCls,
		types.NewJavaTypeVariable("U"),
	})
	if got := retainedErasedParamArgRawBridge(ctxRetain, formalBiFn, true, partialArg); got != "BiFunction" {
		t.Fatalf("expected raw BiFunction bridge for partially-erased arg, got %q", got)
	}
	if got := retainedErasedParamArgRawBridge(ctxStrict, formalBiFn, true, partialArg); got != "" {
		t.Fatalf("Precision mode must not bridge partially-erased arg, got %q", got)
	}

	// Non-generic fixed-Object JDK subtype Properties -> Map<? extends String, ? extends String>
	propsRef := NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.util.Properties"))
	propsRef.Id.SetName("props")
	formalMap := types.NewParameterizedType("java.util.Map", []types.JavaType{
		&types.JavaWildcardType{Variant: "extends", Bound: strCls},
		&types.JavaWildcardType{Variant: "extends", Bound: strCls},
	})
	if got := retainedErasedParamArgRawBridge(ctxRetain, formalMap, true, propsRef); got != "Map" {
		t.Fatalf("expected raw Map bridge for Properties -> Map<? extends String, ? extends String>, got %q", got)
	}
	if got := retainedErasedParamArgRawBridge(ctxStrict, formalMap, true, propsRef); got != "" {
		t.Fatalf("Precision mode must not bridge Properties -> Map, got %q", got)
	}
}

func TestLongtailR22RetainedErasedMethodParamAndBoundedFactoryBridges(t *testing.T) {
	meta := map[string]callbinding.Class{
		"demo/Table": {
			Name:            "demo/Table",
			Public:          true,
			MembersComplete: true,
			ParentsComplete: true,
			Parents:         []string{"java/lang/Object"},
			Signature:       "<K:Ljava/lang/Object;V:Ljava/lang/Object;>Ljava/lang/Object;",
			Methods: []callbinding.Method{
				{
					Name:      "mapValues",
					Desc:      "(Ljava/util/function/BiFunction;)Ldemo/Table;",
					Signature: "<U:Ljava/lang/Object;>(Ljava/util/function/BiFunction<TK;TV;TU;>;)Ldemo/Table<TK;TU;>;",
					Public:    true,
					Generic:   true,
				},
				{
					Name:      "get",
					Desc:      "(Ljava/lang/Object;Ljava/lang/Object;)Ljava/lang/Object;",
					Signature: "(TK;TV;)TV;",
					Public:    true,
					Generic:   true,
				},
			},
		},
		"demo/Ordered": {
			Name:            "demo/Ordered",
			Public:          true,
			MembersComplete: true,
			ParentsComplete: true,
			Parents:         []string{"java/lang/Object"},
			Signature:       "<K:Ljava/lang/Object;V:Ljava/lang/Object;>Ljava/lang/Object;",
			Methods: []callbinding.Method{
				{
					Name:      "<init>",
					Desc:      "(Ljava/util/Comparator;)V",
					Signature: "(Ljava/util/Comparator<TK;>;)V",
					Public:    true,
					Generic:   true,
				},
			},
		},
		"java/util/Comparator": {
			Name:            "java/util/Comparator",
			Public:          true,
			IsInterface:     true,
			MembersComplete: true,
			ParentsComplete: true,
			Parents:         []string{"java/lang/Object"},
			Signature:       "<T:Ljava/lang/Object;>Ljava/lang/Object;",
			Methods: []callbinding.Method{
				{
					Name:      "naturalOrder",
					Desc:      "()Ljava/util/Comparator;",
					Signature: "<T::Ljava/lang/Comparable<-TT;>;>()Ljava/util/Comparator<TT;>;",
					Public:    true,
					Static:    true,
					Generic:   true,
				},
			},
		},
		"java/lang/Comparable": {Name: "java/lang/Comparable", Public: true, IsInterface: true, MembersComplete: true, ParentsComplete: true, Parents: []string{"java/lang/Object"}},
		"java/lang/Object":     {Name: "java/lang/Object", Public: true, MembersComplete: true, ParentsComplete: true},
	}

	mkCtx := func(retain bool) *class_context.ClassContext {
		return &class_context.ClassContext{
			ClassName:            "demo.Ordered",
			ClassSig:             "<K:Ljava/lang/Object;V:Ljava/lang/Object;>Ljava/lang/Object;",
			TypeParams:           []string{"K", "V"},
			RetainUnprovedSource: retain,
			InvocationMetadata: func(name string) (callbinding.Class, bool) {
				c, ok := meta[name]
				return c, ok
			},
			SiblingClassSig: func(name string) (string, map[string]string, bool) {
				c, ok := meta[name]
				if !ok {
					return "", nil, false
				}
				ms := map[string]string{}
				for _, m := range c.Methods {
					ms[class_context.MethodDescKey(m.Name, m.Desc)] = m.Signature
				}
				return c.Signature, ms, true
			},
		}
	}
	ctxRetain := mkCtx(true)
	ctxStrict := mkCtx(false)

	// 1. Partially-erased BiFunction passed to method-generic mapValues(BiFunction<K, V, U>).
	obj := types.NewJavaClass("java.lang.Object")
	voidCls := types.NewJavaClass("java.lang.Void")
	recvTable := NewJavaRef(utils.NewRootVariableId(), nil, types.NewParameterizedType("demo.Table", []types.JavaType{types.NewJavaTypeVariable("K"), voidCls}))
	recvTable.Id.SetName("tbl")
	fnArg := NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.util.function.BiFunction"))
	fnArg.Id.SetName("fn")
	fnArg.WebDeclType = types.NewParameterizedType("java.util.function.BiFunction", []types.JavaType{obj, voidCls, obj})
	callMap := &FunctionCallExpression{
		ClassName:    "demo.Table",
		FunctionName: "mapValues",
		Descriptor:   "(Ljava/util/function/BiFunction;)Ldemo/Table;",
		Kind:         InvokeVirtual,
		Object:       recvTable,
		Arguments:    []JavaValue{fnArg},
	}
	if got := callMap.retainedErasedMethodParamRawBridge(0, fnArg, ctxRetain); got != "BiFunction" {
		t.Fatalf("expected BiFunction raw bridge for method-generic param, got %q", got)
	}
	if got := callMap.retainedErasedMethodParamRawBridge(0, fnArg, ctxStrict); got != "" {
		t.Fatalf("Precision mode must not bridge method-generic param, got %q", got)
	}

	// 2. Bounded zero-arg static factory Comparator.naturalOrder() passed to Comparator<K>.
	thisRef := NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("demo.Ordered"))
	thisRef.IsThis = true
	natCall := &FunctionCallExpression{
		ClassName:    "java.util.Comparator",
		FunctionName: "naturalOrder",
		Descriptor:   "()Ljava/util/Comparator;",
		Kind:         InvokeStatic,
		IsStatic:     true,
		Object:       NewJavaClassValue(types.NewJavaClass("java.util.Comparator")),
	}
	ctorCall := &FunctionCallExpression{
		ClassName:       "demo.Ordered",
		FunctionName:    "<init>",
		Descriptor:      "(Ljava/util/Comparator;)V",
		Kind:            InvokeSpecial,
		IsSpecialInvoke: true,
		Object:          thisRef,
		Arguments:       []JavaValue{natCall},
	}
	if got := ctorCall.retainedBoundedZeroArgFactoryRawBridge(0, types.NewJavaClass("java.util.Comparator"), false, natCall, ctxRetain); got != "Comparator" {
		t.Fatalf("expected Comparator raw bridge for bounded zero-arg factory, got %q", got)
	}
	if got := ctorCall.retainedBoundedZeroArgFactoryRawBridge(0, types.NewJavaClass("java.util.Comparator"), false, natCall, ctxStrict); got != "" {
		t.Fatalf("Precision mode must not bridge bounded zero-arg factory, got %q", got)
	}

	// 3. Sentinel Object arg into parameterized receiver Table<K, Table<K, V>>.get(K, DEFAULT).
	nestedTable := types.NewParameterizedType("demo.Table", []types.JavaType{types.NewJavaTypeVariable("K"), types.NewJavaTypeVariable("V")})
	outerRecv := NewJavaRef(utils.NewRootVariableId(), nil, types.NewParameterizedType("demo.Table", []types.JavaType{types.NewJavaTypeVariable("K"), nestedTable}))
	outerRecv.Id.SetName("out")
	keyArg := NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaTypeVariable("K"))
	keyArg.Id.SetName("k")
	sentinelArg := NewJavaRef(utils.NewRootVariableId(), nil, obj)
	sentinelArg.Id.SetName("DEFAULT")
	getCall := &FunctionCallExpression{
		ClassName:    "demo.Table",
		FunctionName: "get",
		Descriptor:   "(Ljava/lang/Object;Ljava/lang/Object;)Ljava/lang/Object;",
		Kind:         InvokeVirtual,
		Object:       outerRecv,
		Arguments:    []JavaValue{keyArg, sentinelArg},
	}
	if got := getCall.retainedErasedObjectArgReceiverRawCast(ctxRetain); got != "demo.Table" {
		t.Fatalf("expected raw demo.Table receiver erase for Object sentinel arg, got %q", got)
	}
	if got := getCall.retainedErasedObjectArgReceiverRawCast(ctxStrict); got != "" {
		t.Fatalf("Precision mode must not erase receiver for Object sentinel arg, got %q", got)
	}
}

func TestLongtailR22RetainedDisambiguateGenericStaticOverload(t *testing.T) {
	meta := map[string]callbinding.Class{
		"demo/Traversal": {
			Name:            "demo/Traversal",
			Public:          true,
			MembersComplete: true,
			ParentsComplete: true,
			Parents:         []string{"java/lang/Object"},
			Methods: []callbinding.Method{
				{
					Name:      "bfs",
					Desc:      "(Ljava/lang/Object;Ljava/util/function/Function;)Ljava/lang/Iterable;",
					Signature: "<V:Ljava/lang/Object;>(TV;Ljava/util/function/Function<TV;Ljava/lang/Iterable<TV;>;>;)Ljava/lang/Iterable<TV;>;",
					Public:    true,
					Static:    true,
					Generic:   true,
				},
				{
					Name:      "bfs",
					Desc:      "(Ljava/lang/Iterable;Ljava/util/function/Function;)Ljava/lang/Iterable;",
					Signature: "<V:Ljava/lang/Object;>(Ljava/lang/Iterable<TV;>;Ljava/util/function/Function<TV;Ljava/lang/Iterable<TV;>;>;)Ljava/lang/Iterable<TV;>;",
					Public:    true,
					Static:    true,
					Generic:   true,
				},
			},
		},
		"java/lang/Iterable":          {Name: "java/lang/Iterable", Public: true, IsInterface: true, MembersComplete: true, ParentsComplete: true, Parents: []string{"java/lang/Object"}},
		"java/util/List":              {Name: "java/util/List", Public: true, IsInterface: true, MembersComplete: true, ParentsComplete: true, Parents: []string{"java/lang/Iterable"}},
		"java/util/function/Function": {Name: "java/util/function/Function", Public: true, IsInterface: true, MembersComplete: true, ParentsComplete: true, Parents: []string{"java/lang/Object"}},
		"java/lang/Object":            {Name: "java/lang/Object", Public: true, MembersComplete: true, ParentsComplete: true},
	}

	mkCtx := func(retain bool) *class_context.ClassContext {
		return &class_context.ClassContext{
			ClassName:            "demo.Traversal",
			RetainUnprovedSource: retain,
			InvocationMetadata: func(name string) (callbinding.Class, bool) {
				c, ok := meta[name]
				return c, ok
			},
		}
	}

	listArg := NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.util.List"))
	listArg.Id.SetName("starts")
	mrefArg := NewCustomValue(func(*class_context.ClassContext) string { return "g::neighbors" }, func() types.JavaType {
		return types.NewJavaClass("java.util.function.Function")
	})
	mrefArg.IsMethodRef = true
	call := &FunctionCallExpression{
		ClassName:    "demo.Traversal",
		FunctionName: "bfs",
		Descriptor:   "(Ljava/lang/Iterable;Ljava/util/function/Function;)Ljava/lang/Iterable;",
		Kind:         InvokeStatic,
		IsStatic:     true,
		Object:       NewJavaClassValue(types.NewJavaClass("demo.Traversal")),
		Arguments:    []JavaValue{listArg, mrefArg},
		FuncType: &types.JavaFuncType{
			ParamTypes: []types.JavaType{types.NewJavaClass("java.lang.Iterable"), types.NewJavaClass("java.util.function.Function")},
			ReturnType: types.NewJavaClass("java.lang.Iterable"),
		},
	}

	gotRetain := call.retainedDisambiguateGenericStaticOverload(mkCtx(true))
	if !strings.Contains(gotRetain, "<java.lang.Void>bfs(") || !strings.Contains(gotRetain, "(Iterable)(starts)") || !strings.HasPrefix(gotRetain, "((Iterable)(") {
		t.Fatalf("unexpected disambiguated static generic call: %q", gotRetain)
	}
	if gotStrict := call.retainedDisambiguateGenericStaticOverload(mkCtx(false)); gotStrict != "" {
		t.Fatalf("Precision mode must not emit Void witness disambiguation, got %q", gotStrict)
	}
}
