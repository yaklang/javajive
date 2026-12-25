package values

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestSatisfiesParameterizedTypeBoundWildcardContainment(t *testing.T) {
	meta := map[string]callbinding.Class{
		"example/Copyable": {
			Name:            "example/Copyable",
			Signature:       "<T::Lexample/Copyable<+TT;>;>Ljava/lang/Object;",
			ParentsComplete: true,
			MembersComplete: true,
		},
		"example/Body": {
			Name:            "example/Body",
			Signature:       "Ljava/lang/Object;Lexample/Copyable<Lexample/Body;>;",
			Parents:         []string{"java/lang/Object", "example/Copyable"},
			ParentsComplete: true,
			MembersComplete: true,
		},
		"java/lang/Number": {
			Name:            "java/lang/Number",
			Parents:         []string{"java/lang/Object"},
			ParentsComplete: true,
			MembersComplete: true,
		},
		"java/lang/Integer": {
			Name:            "java/lang/Integer",
			Parents:         []string{"java/lang/Number"},
			ParentsComplete: true,
			MembersComplete: true,
		},
		"java/lang/String": {
			Name:            "java/lang/String",
			Parents:         []string{"java/lang/Object"},
			ParentsComplete: true,
			MembersComplete: true,
		},
		"java/lang/Object": {
			Name:            "java/lang/Object",
			ParentsComplete: true,
			MembersComplete: true,
		},
	}
	ctx := &class_context.ClassContext{
		ClassName:       "example.Joint",
		ClassSig:        "<T::Lexample/Body;>Ljava/lang/Object;",
		ClassTypeParams: []string{"T"},
		TypeParams:      []string{"T"},
		InvocationMetadata: func(name string) (callbinding.Class, bool) {
			c, ok := meta[name]
			return c, ok
		},
	}

	unboundedCopyable := types.NewParameterizedType("example.Copyable", []types.JavaType{&types.JavaWildcardType{}})
	if !satisfiesParameterizedTypeBound(ctx, types.NewJavaTypeVariable("T"), unboundedCopyable, 0) {
		t.Fatal("T extends Body (implements Copyable<Body>) must satisfy Copyable<?>")
	}
	if satisfiesParameterizedTypeBound(ctx, types.NewJavaClass("java.lang.String"), unboundedCopyable, 0) {
		t.Fatal("String must not satisfy Copyable<?>")
	}

	boxExtendsNum := types.NewParameterizedType("example.Box", []types.JavaType{&types.JavaWildcardType{Variant: "extends", Bound: types.NewJavaClass("java.lang.Number")}})
	boxInt := types.NewParameterizedType("example.Box", []types.JavaType{types.NewJavaClass("java.lang.Integer")})
	boxStr := types.NewParameterizedType("example.Box", []types.JavaType{types.NewJavaClass("java.lang.String")})
	if !satisfiesParameterizedTypeBound(ctx, boxInt, boxExtendsNum, 0) {
		t.Fatal("Box<Integer> must satisfy Box<? extends Number>")
	}
	if satisfiesParameterizedTypeBound(ctx, boxStr, boxExtendsNum, 0) {
		t.Fatal("Box<String> must not satisfy Box<? extends Number>")
	}

	boxSuperInt := types.NewParameterizedType("example.Box", []types.JavaType{&types.JavaWildcardType{Variant: "super", Bound: types.NewJavaClass("java.lang.Integer")}})
	boxNum := types.NewParameterizedType("example.Box", []types.JavaType{types.NewJavaClass("java.lang.Number")})
	if !satisfiesParameterizedTypeBound(ctx, boxNum, boxSuperInt, 0) {
		t.Fatal("Box<Number> must satisfy Box<? super Integer>")
	}
	if satisfiesParameterizedTypeBound(ctx, boxStr, boxSuperInt, 0) {
		t.Fatal("Box<String> must not satisfy Box<? super Integer>")
	}
}

func TestWildcardSuperConstructorSubtypeRawCast(t *testing.T) {
	meta := map[string]callbinding.Class{
		"java/util/stream/BaseStream": {
			Name:            "java/util/stream/BaseStream",
			Parents:         []string{"java/lang/Object"},
			ParentsComplete: true,
			MembersComplete: true,
		},
		"java/util/stream/Stream": {
			Name:            "java/util/stream/Stream",
			Parents:         []string{"java/util/stream/BaseStream"},
			ParentsComplete: true,
			MembersComplete: true,
		},
	}
	ctx := &class_context.ClassContext{
		ClassName:       "example.SubStream",
		SupperClassName: "example.BaseStreamHolder",
		ClassTypeParams: []string{"T"},
		TypeParams:      []string{"T"},
		InvocationMetadata: func(name string) (callbinding.Class, bool) {
			c, ok := meta[name]
			return c, ok
		},
	}
	desc := "(Ljava/util/stream/BaseStream;)V"
	mt, err := types.ParseMethodDescriptor(desc)
	if err != nil {
		t.Fatal(err)
	}
	thisRef := NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("example.SubStream"))
	thisRef.IsThis = true
	call := NewFunctionCallExpression(thisRef, NewJavaClassMember("example.BaseStreamHolder", "<init>", desc, mt), mt.FunctionType())
	call.IsSpecialInvoke = true
	call.Descriptor = desc
	streamWild := types.NewParameterizedType("java.util.stream.Stream", []types.JavaType{&types.JavaWildcardType{Variant: "extends", Bound: types.NewJavaTypeVariable("T")}})
	call.Arguments = []JavaValue{NewJavaRef(utils.NewRootVariableId(), nil, streamWild)}

	ctx.RetainUnprovedSource = false
	if got := call.wildcardObjectParamRawCast(0, ctx); got != "" {
		t.Fatalf("precision mode got %q, want empty", got)
	}
	ctx.RetainUnprovedSource = true
	if got := call.wildcardObjectParamRawCast(0, ctx); got != "Stream" {
		t.Fatalf("retained mode got %q, want Stream", got)
	}
}

func TestCollectionAddAllWildcardTypeVarReceiver(t *testing.T) {
	ctx := &class_context.ClassContext{
		ClassName:        "example.CollectorUtil",
		ClassTypeParams:  []string{"T"},
		TypeParams:       []string{"T", "C"},
		CurrentMethodSig: "<C::Ljava/util/Collection<-TT;>;>(TC;)TC;",
	}
	desc := "(Ljava/util/Collection;)Z"
	mt, err := types.ParseMethodDescriptor(desc)
	if err != nil {
		t.Fatal(err)
	}
	recv := NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaTypeVariable("C"))
	call := NewFunctionCallExpression(recv, NewJavaClassMember("java.util.Collection", "addAll", desc, mt), mt.FunctionType())
	call.Descriptor = desc
	call.Arguments = []JavaValue{NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.util.List"))}

	ctx.RetainUnprovedSource = false
	if got := call.collectionAddWildcardReceiverRawCast(ctx); got != "" {
		t.Fatalf("precision mode got %q, want empty", got)
	}
	ctx.RetainUnprovedSource = true
	if got := call.collectionAddWildcardReceiverRawCast(ctx); got != "java.util.Collection" {
		t.Fatalf("retained mode got %q, want java.util.Collection", got)
	}
}

func TestGenericMethodWitnessThroughBoundedTypeVarFormal(t *testing.T) {
	addToMapDesc := "(Ljava/util/Map;Ljava/lang/Object;Ljava/lang/Object;)V"
	addToMapSig := "<K:Ljava/lang/Object;V:Ljava/lang/Object;M::Ljava/util/Map<TK;TV;>;>(TM;TK;TV;)V"
	meta := map[string]callbinding.Class{
		"example/Sub": {
			Name:            "example/Sub",
			Parents:         []string{"example/Base"},
			ParentsComplete: true,
			MembersComplete: true,
		},
		"example/Base": {
			Name:            "example/Base",
			Parents:         []string{"java/lang/Object"},
			ParentsComplete: true,
			MembersComplete: true,
			Methods: []callbinding.Method{
				{Name: "putEntry", Desc: addToMapDesc, Signature: addToMapSig, Static: true, Generic: true},
			},
		},
	}
	ctx := &class_context.ClassContext{
		ClassName:        "example.Sub",
		TypeParams:       []string{"K", "V", "M"},
		CurrentMethodSig: "<K:Ljava/lang/Object;V:Ljava/lang/Object;M::Ljava/util/Map<TK;TV;>;>(TM;)V",
		InvocationMetadata: func(name string) (callbinding.Class, bool) {
			c, ok := meta[name]
			return c, ok
		},
	}
	mt, err := types.ParseMethodDescriptor(addToMapDesc)
	if err != nil {
		t.Fatal(err)
	}
	call := NewFunctionCallExpression(nil, NewJavaClassMember("example.Sub", "putEntry", addToMapDesc, mt), mt.FunctionType())
	call.IsStatic = true
	call.Descriptor = addToMapDesc
	call.Arguments = []JavaValue{
		NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaTypeVariable("M")),
		NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.lang.Object")),
		NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.lang.Object")),
	}

	ctx.RetainUnprovedSource = false
	if got := call.genericMethodWitnessArgParamType(1, ctx); got != nil {
		t.Fatalf("precision mode got %v, want nil", got)
	}

	ctx.RetainUnprovedSource = true
	gotK := call.genericMethodWitnessArgParamType(1, ctx)
	gotV := call.genericMethodWitnessArgParamType(2, ctx)
	if gotK == nil || gotK.String(ctx) != "K" || gotV == nil || gotV.String(ctx) != "V" {
		t.Fatalf("retained mode got (%v, %v), want (K, V)", gotK, gotV)
	}

	// Nil InvocationMetadata must fail closed without panicking.
	ctx.InvocationMetadata = nil
	if got := call.genericMethodWitnessArgParamType(1, ctx); got != nil {
		t.Fatalf("nil metadata got %v, want nil", got)
	}
}

func TestFunctionalTypeVariablesErasedSharedMethodFormal(t *testing.T) {
	mappingDesc := "(Ljava/util/function/Function;Ljava/util/stream/Collector;)Ljava/util/stream/Collector;"
	mappingSig := "<T:Ljava/lang/Object;U:Ljava/lang/Object;A:Ljava/lang/Object;R:Ljava/lang/Object;>(Ljava/util/function/Function<-TT;+TU;>;Ljava/util/stream/Collector<-TU;TA;TR;>;)Ljava/util/stream/Collector<TT;*TR;>;"
	mapDesc := "(Ljava/util/function/Function;)Ljava/util/stream/Stream;"
	mapSig := "<R:Ljava/lang/Object;>(Ljava/util/function/Function<-TT;+TR;>;)Ljava/util/stream/Stream<TR;>;"

	ctx := &class_context.ClassContext{
		ClassName:       "example.Caller",
		ClassTypeParams: []string{"K", "V"},
		TypeParams:      []string{"K", "V"},
		SiblingClassSig: func(internal string) (string, map[string]string, bool) {
			switch internal {
			case "example/CollectorsLike":
				return "Ljava/lang/Object;", map[string]string{class_context.MethodDescKey("mapping", mappingDesc): mappingSig}, true
			case "example/StreamLike":
				return "<T:Ljava/lang/Object;>Ljava/lang/Object;", map[string]string{class_context.MethodDescKey("map", mapDesc): mapSig}, true
			}
			return "", nil, false
		},
	}

	entryWildObj := types.NewParameterizedType("java.util.Map$Entry", []types.JavaType{&types.JavaWildcardType{}, types.NewJavaClass("java.lang.Object")})
	fnType := types.NewParameterizedType("java.util.function.Function", []types.JavaType{entryWildObj, types.NewJavaClass("java.lang.Object")})
	fnArg := NewJavaRef(utils.NewRootVariableId(), nil, fnType)
	colArg := NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.util.stream.Collector"))

	mappingMT, _ := types.ParseMethodDescriptor(mappingDesc)
	mappingCall := NewFunctionCallExpression(nil, NewJavaClassMember("example.CollectorsLike", "mapping", mappingDesc, mappingMT), mappingMT.FunctionType())
	mappingCall.IsStatic = true
	mappingCall.Descriptor = mappingDesc
	mappingCall.Arguments = []JavaValue{fnArg, colArg}

	ctx.RetainUnprovedSource = false
	if got := mappingCall.nestedGenericErasureArgCast(0, fnArg, ctx); got != "" {
		t.Fatalf("precision mode got %q, want empty", got)
	}
	ctx.RetainUnprovedSource = true
	if got := mappingCall.nestedGenericErasureArgCast(0, fnArg, ctx); got != "Function" {
		t.Fatalf("retained mode mapping got %q, want Function", got)
	}

	// Single-parameter generic map(Function<? super T, ? extends R>) has no sibling sharing R: do not erase.
	mapMT, _ := types.ParseMethodDescriptor(mapDesc)
	recv := NewJavaRef(utils.NewRootVariableId(), nil, types.NewParameterizedType("example.StreamLike", []types.JavaType{types.NewJavaClass("java.lang.String")}))
	mapCall := NewFunctionCallExpression(recv, NewJavaClassMember("example.StreamLike", "map", mapDesc, mapMT), mapMT.FunctionType())
	mapCall.Descriptor = mapDesc
	mapCall.Arguments = []JavaValue{fnArg}
	if got := mapCall.nestedGenericErasureArgCast(0, fnArg, ctx); got != "" {
		t.Fatalf("single-parameter map got unexpected erasure cast %q", got)
	}
}

func TestScopedFieldStoreViewTypeVarReceiverBound(t *testing.T) {
	ctx := &class_context.ClassContext{
		ClassName:       "example.PairHolder",
		ClassSig:        "<T:Ljava/lang/Object;S::Ljava/util/Spliterator<TT;>;SS:Lexample/PairHolder<TT;TS;TSS;>;>Ljava/lang/Object;",
		ClassTypeParams: []string{"T", "S", "SS"},
		TypeParams:      []string{"T", "S", "SS"},
		SiblingClassSig: func(internal string) (string, map[string]string, bool) {
			if internal == "example/PairHolder" {
				return "<T:Ljava/lang/Object;S::Ljava/util/Spliterator<TT;>;SS:Lexample/PairHolder<TT;TS;TSS;>;>Ljava/lang/Object;", nil, true
			}
			return "", nil, false
		},
		SiblingFieldSig: func(internal, field string) (string, bool) {
			if internal == "example/PairHolder" && field == "source" {
				return "TS;", true
			}
			return "", false
		},
	}

	recv := NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaTypeVariable("SS"))
	spliteratorType := types.NewJavaClass("java.util.Spliterator")
	field := NewRefMember(recv, "source", spliteratorType)
	field.HasOriginPC = true
	field.OriginPC = 42
	field.MarkOriginalFieldWrite(NewJavaClassMember("example.PairHolder", "source", "Ljava/util/Spliterator;", spliteratorType), 42)
	val := NewJavaRef(utils.NewRootVariableId(), nil, spliteratorType)

	ctx.RetainUnprovedSource = false
	if got := ScopedFieldStoreView(ctx, field, val); got != nil {
		t.Fatalf("precision mode got %v, want nil", got)
	}
	ctx.RetainUnprovedSource = true
	got := ScopedFieldStoreView(ctx, field, val)
	if got == nil || got.String(ctx) != "S" {
		t.Fatalf("retained mode got %v, want S", got)
	}
}

func TestBindOtherMethodArgumentsSkipsUntargetedObjectFunctionalSibling(t *testing.T) {
	collapseDesc := "(Ljava/util/function/Function;Ljava/util/function/BiFunction;Ljava/util/function/BinaryOperator;)Ljava/lang/Object;"
	collapseSig := "<R:Ljava/lang/Object;>(Ljava/util/function/Function<TT;TR;>;Ljava/util/function/BiFunction<TR;TT;TR;>;Ljava/util/function/BinaryOperator<TR;>;)Ljava/lang/Object;"
	ctx := &class_context.ClassContext{
		ClassName:            "example.Pipeline",
		ClassSig:             "<T:Ljava/lang/Object;>Ljava/lang/Object;",
		ClassTypeParams:      []string{"T"},
		CurrentMethodSig:     "<R:Ljava/lang/Object;A:Ljava/lang/Object;>(Ljava/util/stream/Collector<-TT;TA;TR;>;)Ljava/lang/Object;",
		TypeParams:           []string{"T", "R", "A"},
		RetainUnprovedSource: true,
		MethodSignatures: map[string]string{
			class_context.MethodSigKey("collapseInternal", 3): collapseSig,
		},
		MethodSignaturesByDesc: map[string]string{
			class_context.MethodDescKey("collapseInternal", collapseDesc): collapseSig,
		},
	}

	mt, _ := types.ParseMethodDescriptor(collapseDesc)
	thisRef := NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("example.Pipeline"))
	thisRef.IsThis = true
	obj := types.NewJavaClass("java.lang.Object")

	fnLam := NewCustomValue(nil, func() types.JavaType {
		return types.NewParameterizedType("java.util.function.Function", []types.JavaType{obj, obj})
	})
	fnLam.Flag = "lambda"
	fnRef := NewJavaRef(utils.NewRootVariableId(), fnLam, fnLam.Type())

	biLam := NewCustomValue(nil, func() types.JavaType {
		return types.NewParameterizedType("java.util.function.BiFunction", []types.JavaType{obj, obj, obj})
	})
	biLam.Flag = "lambda"
	biRef := NewJavaRef(utils.NewRootVariableId(), biLam, biLam.Type())

	collectorType := types.NewParameterizedType("java.util.stream.Collector", []types.JavaType{
		&types.JavaWildcardType{Variant: "super", Bound: types.NewJavaTypeVariable("T")},
		types.NewJavaTypeVariable("A"),
		types.NewJavaTypeVariable("R"),
	})
	colRef := NewJavaRef(utils.NewRootVariableId(), nil, collectorType)
	combDesc := "()Ljava/util/function/BinaryOperator;"
	combMT, _ := types.ParseMethodDescriptor(combDesc)
	combCall := NewFunctionCallExpression(colRef, NewJavaClassMember("java.util.stream.Collector", "combiner", combDesc, combMT), combMT.FunctionType())
	combCall.Descriptor = combDesc

	call := NewFunctionCallExpression(thisRef, NewJavaClassMember("example.Pipeline", "collapseInternal", collapseDesc, mt), mt.FunctionType())
	call.Descriptor = collapseDesc
	call.Arguments = []JavaValue{fnRef, biRef, combCall}

	got0 := call.FunctionalTargetParamType(0, ctx)
	got1 := call.FunctionalTargetParamType(1, ctx)
	if got0 == nil || got0.String(ctx) != "Function<T, A>" {
		t.Fatalf("arg 0 target = %v, want Function<T, A>", got0)
	}
	if got1 == nil || got1.String(ctx) != "BiFunction<A, T, A>" {
		t.Fatalf("arg 1 target = %v, want BiFunction<A, T, A>", got1)
	}
}
