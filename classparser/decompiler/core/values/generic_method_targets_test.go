package values

import (
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	"testing"
)

func TestGenericMethodReturnWitnesses(t *testing.T) {
	const desc = "(Ljava/util/function/BiFunction;)Ljava/util/function/BiFunction;"
	mt, err := types.ParseMethodDescriptor(desc)
	if err != nil {
		t.Fatal(err)
	}
	ctx := &class_context.ClassContext{
		ClassName: "example.Owner", TypeParams: []string{"K", "V"},
		ClassSig: "<K:Ljava/lang/Object;V:Ljava/lang/Object;>Ljava/lang/Object;",
		MethodSignaturesByDesc: map[string]string{
			class_context.MethodDescKey("wrap", desc): "<T:Ljava/lang/Object;U:Ljava/lang/Object;R:Ljava/lang/Object;>(Ljava/util/function/BiFunction<-TT;-TU;+TR;>;)Ljava/util/function/BiFunction<-TT;-TU;+TR;>;",
		},
	}
	this := NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass(ctx.ClassName))
	this.IsThis = true
	member := &JavaClassMember{Name: ctx.ClassName, Member: "wrap", Description: desc, JavaType: mt}
	call := NewFunctionCallExpression(this, member, mt.FunctionType())
	call.Descriptor = desc
	_, args, _ := types.ParseMethodSignatureFull("(Ljava/util/function/BiFunction<-TK;-TV;+TV;>;)V", ctx)
	call.Arguments = []JavaValue{NewJavaRef(utils.NewRootVariableId(), nil, args[0])}
	got := call.inferredGenericMethodReturn(ctx)
	if got == nil || got.String(ctx) != "BiFunction<? super K, ? super V, ? extends V>" {
		t.Fatalf("wrapper return = %v", got)
	}
	call.Arguments[0] = NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.util.function.BiFunction"))
	if got := call.inferredGenericMethodReturn(ctx); got != nil {
		t.Fatalf("raw witness = %v", got)
	}
	// An equally named method with a different descriptor is not evidence.
	call.Descriptor = "(Ljava/lang/Object;)Ljava/util/function/BiFunction;"
	if got := call.inferredGenericMethodReturn(ctx); got != nil {
		t.Fatalf("wrong overload = %v", got)
	}
}

func TestRawGenericOwnerFluentChainDoesNotSpeculateMethodVariables(t *testing.T) {
	const links = 32
	const owner = "example/Builder"
	const desc = "()Lexample/Builder;"
	queries := 0
	ctx := &class_context.ClassContext{
		SiblingClassSig: func(name string) (string, map[string]string, bool) {
			queries++
			if queries > links*20 {
				t.Fatal("exponential speculation through raw generic receiver", queries)
			}
			if name != owner {
				return "", nil, false
			}
			return "<T:Ljava/lang/Object;>Ljava/lang/Object;", map[string]string{
				class_context.MethodDescKey("step", desc): "()Lexample/Builder<TT;>;",
			}, true
		},
	}
	mt, err := types.ParseMethodDescriptor(desc)
	if err != nil {
		t.Fatal(err)
	}
	var value JavaValue = NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("example.Builder"))
	var last *FunctionCallExpression
	for i := 0; i < links; i++ {
		last = NewFunctionCallExpression(value, &JavaClassMember{Name: "example.Builder", Member: "step", Description: desc, JavaType: mt}, mt.FunctionType())
		last.Descriptor = desc
		value = last
	}
	if got := last.inferredGenericMethodReturn(ctx); got != nil {
		t.Fatal("class variable invented as method result witness", got)
	}
	if raw, args := last.receiverParamTypeArgs(ctx); raw != "" || len(args) != 0 {
		t.Fatal("raw receiver invented parameterization", raw, args)
	}
}

func TestInheritedRawGenericChainQueryCacheDoesNotOutliveTypeChanges(t *testing.T) {
	const links = 32
	const desc = "()Lexample/Child;"
	queries := 0
	ctx := &class_context.ClassContext{SiblingClassSig: func(name string) (string, map[string]string, bool) {
		queries++
		if queries > links*30 {
			t.Fatal("repeated inherited chain proof", queries)
		}
		switch name {
		case "example/Child":
			return "<T:Ljava/lang/Object;>Lexample/Parent<TT;>;", map[string]string{}, true
		case "example/Parent":
			return "<A:Ljava/lang/Object;>Ljava/lang/Object;", map[string]string{class_context.MethodDescKey("step", desc): "()Lexample/Child<TA;>;"}, true
		}
		return "", nil, false
	}}
	mt, err := types.ParseMethodDescriptor(desc)
	if err != nil {
		t.Fatal(err)
	}
	root := NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("example.Child"))
	var receiver JavaValue = root
	var last *FunctionCallExpression
	for i := 0; i < links; i++ {
		last = NewFunctionCallExpression(receiver, &JavaClassMember{Name: "example.Child", Member: "step", Description: desc, JavaType: mt}, mt.FunctionType())
		last.Descriptor = desc
		receiver = last
	}
	if raw, args := last.receiverParamTypeArgs(ctx); raw != "" || len(args) != 0 {
		t.Fatal("raw inherited receiver acquired arguments", raw, args)
	}
	queries = 0
	root.ResetVarType(types.NewParameterizedType("example.Child", []types.JavaType{types.NewJavaClass("java.lang.String")}))
	raw, args := last.receiverParamTypeArgs(ctx)
	if !sameErasureClassName(raw, "example.Child") || len(args) != 1 || args[0].String(ctx) != "String" {
		t.Fatal("query reused stale unknown after reference type change", raw, args)
	}
	queries = 0
	root.ResetVarType(types.NewJavaClass("example.Child"))
	if raw, args := last.receiverParamTypeArgs(ctx); raw != "" || len(args) != 0 {
		t.Fatal("query reused stale positive after erasure", raw, args)
	}
}

func TestGenericMethodBindingRejectsConflictingAndInvariantWitnesses(t *testing.T) {
	ctx := &class_context.ClassContext{TypeParams: []string{"K", "V", "T"}}
	parse := func(sig string) types.JavaType {
		_, params, _ := types.ParseMethodSignatureFull("("+sig+")V", ctx)
		return params[0]
	}
	for _, tc := range []struct{ pattern, actual string }{
		{"Ljava/util/Map<TT;TT;>;", "Ljava/util/Map<TK;TV;>;"},
		{"Ljava/util/List<Ljava/util/List<TT;>;>;", "Ljava/util/List<+Ljava/util/List<TK;>;>;"},
		{"Ljava/util/function/Function<-TT;TT;>;", "Ljava/util/function/Function<+TK;TK;>;"},
	} {
		if bindMethodTypeArguments(parse(tc.pattern), parse(tc.actual), map[string]bool{"T": true}, map[string]types.JavaType{}) {
			t.Fatalf("inconsistent witness accepted: %s <- %s", tc.pattern, tc.actual)
		}
	}
}

func TestFunctionalFactoryReturnTarget(t *testing.T) {
	const desc = "(Ljava/util/function/Supplier;Ljava/util/concurrent/Executor;)Ljava/util/concurrent/CompletableFuture;"
	mt, err := types.ParseMethodDescriptor(desc)
	if err != nil {
		t.Fatal(err)
	}
	ctx := &class_context.ClassContext{TypeParams: []string{"K", "V"}}
	member := &JavaClassMember{Name: "java.util.concurrent.CompletableFuture", Member: "supplyAsync", Description: desc, JavaType: mt}
	call := NewFunctionCallExpression(nil, member, mt.FunctionType())
	call.IsStatic = true
	call.Descriptor = desc
	for _, p := range mt.FunctionType().ParamTypes {
		call.Arguments = append(call.Arguments, NewJavaRef(utils.NewRootVariableId(), nil, p))
	}
	_, _, expected := types.ParseMethodSignatureFull("()Ljava/util/concurrent/CompletableFuture<Ljava/util/Map<TK;TV;>;>;", ctx)
	got := call.FunctionalReturnArgumentTargets(expected, ctx)
	if len(got) != 1 || got[0].String(ctx) != "Supplier<Map<K, V>>" {
		t.Fatalf("targets = %v", got)
	}
	// No use target may be invented from a raw return or a different overload.
	if got := call.FunctionalReturnArgumentTargets(types.NewJavaClass("java.util.concurrent.CompletableFuture"), ctx); len(got) != 0 {
		t.Fatalf("raw return = %v", got)
	}
	call.FunctionName = "other"
	if got := call.FunctionalReturnArgumentTargets(expected, ctx); len(got) != 0 {
		t.Fatalf("unknown factory = %v", got)
	}
}

// A long non-generic fluent chain must not recursively resolve each prefix
// twice. Count declaration queries instead of asserting a machine-dependent
// duration; the former implementation grows exponentially in chain length.
func TestGenericReceiverChainDoesNotRepeatSpeculativeInference(t *testing.T) {
	const owner = "java.lang.StringBuilder"
	const desc = "()Ljava/lang/StringBuilder;"
	mt, err := types.ParseMethodDescriptor(desc)
	if err != nil {
		t.Fatal(err)
	}
	queries := 0
	ctx := &class_context.ClassContext{SiblingClassSig: func(string) (string, map[string]string, bool) { queries++; return "", nil, false }}
	var receiver JavaValue = NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass(owner))
	for i := 0; i < 24; i++ {
		call := NewFunctionCallExpression(receiver, &JavaClassMember{Name: owner, Member: "step", Description: desc, JavaType: mt}, mt.FunctionType())
		call.Descriptor = desc
		receiver = call
	}
	final := receiver.(*FunctionCallExpression)
	final.receiverParamTypeArgs(ctx)
	if queries > 48 {
		t.Fatalf("repeated generic lookup on non-generic chain: %d", queries)
	}
}

// A method formal and a concrete class may have the same binary spelling.
// Only the Signature T-reference is an inference variable, including beneath
// arrays, invariant type arguments and wildcard bounds.
func TestGenericMethodWitnessRequiresVariableRole(t *testing.T) {
	for _, row := range []struct {
		name, pattern, actual string
		want, bound           bool
	}{
		{"formal", "TT;", "Ljava/lang/String;", true, true},
		{"literal different", "LT;", "Ljava/lang/String;", false, false},
		{"literal same", "LT;", "LT;", true, false},
		{"formal array", "[TT;", "[Ljava/lang/String;", true, true},
		{"literal array", "[LT;", "[Ljava/lang/String;", false, false},
		{"formal argument", "Ljava/util/List<TT;>;", "Ljava/util/List<Ljava/lang/String;>;", true, true},
		{"literal argument", "Ljava/util/List<LT;>;", "Ljava/util/List<Ljava/lang/String;>;", false, false},
		{"literal wildcard bound", "Ljava/util/List<+LT;>;", "Ljava/util/List<+Ljava/lang/String;>;", false, false},
	} {
		t.Run(row.name, func(t *testing.T) {
			bindings := map[string]types.JavaType{}
			got := bindMethodTypeArguments(types.ParseSignature(row.pattern), types.ParseSignature(row.actual), map[string]bool{"T": true}, bindings)
			if got != row.want || (bindings["T"] != nil) != row.bound {
				t.Fatalf("witness=%v bindings=%v", got, bindings)
			}
		})
	}
}

func TestSolveBareMethodTypeConstraintsMeetsLUB(t *testing.T) {
	tVar := types.NewJavaTypeVariable("T")
	stringArg := NewJavaLiteral("x", types.NewJavaClass("java.lang.String"))
	integerArg := NewJavaLiteral(1, types.NewJavaClass("java.lang.Integer"))
	bindings, ok := solveBareMethodTypeConstraints(
		[]types.JavaType{tVar, tVar},
		[]JavaValue{stringArg, integerArg},
		[]string{"T"}, &class_context.ClassContext{})
	if !ok || bindings["T"] == nil {
		t.Fatal("bare type variables did not meet at a common bound")
	}
	if name, _ := types.ClassFQNOf(bindings["T"]); name != "java.lang.Object" && name != "java.lang.Comparable" {
		t.Fatalf("T bound = %v", bindings["T"])
	}

	nullArg := NewJavaLiteral("null", types.NewJavaClass("java.lang.Object"))
	bindings, ok = solveBareMethodTypeConstraints(
		[]types.JavaType{tVar, tVar},
		[]JavaValue{nullArg, stringArg},
		[]string{"T"}, &class_context.ClassContext{})
	if !ok || !typeFQNEqualsForTest(bindings["T"], types.NewJavaClass("java.lang.String")) {
		t.Fatalf("null arm did not contribute no bound: %v %v", bindings, ok)
	}
}

func TestSolveBareMethodTypeConstraintsRejectsInvariantNesting(t *testing.T) {
	tVar := types.NewJavaTypeVariable("T")
	listParam := types.NewParameterizedType("java.util.List", []types.JavaType{tVar})
	stringArg := NewJavaLiteral("x", types.NewJavaClass("java.lang.String"))
	if _, ok := solveBareMethodTypeConstraints(
		[]types.JavaType{listParam, tVar},
		[]JavaValue{stringArg, stringArg},
		[]string{"T"}, &class_context.ClassContext{}); ok {
		t.Fatal("nested invariant type variable was treated as bare")
	}
}

func typeFQNEqualsForTest(a, b types.JavaType) bool {
	an, aok := types.ClassFQNOf(a)
	bn, bok := types.ClassFQNOf(b)
	return aok && bok && an == bn
}

func TestInferredGenericMethodReturnUsesConstraintSolver(t *testing.T) {
	const desc = "(Ljava/lang/Object;Ljava/lang/Object;)Ljava/lang/Object;"
	mt, err := types.ParseMethodDescriptor(desc)
	if err != nil {
		t.Fatal(err)
	}
	ctx := &class_context.ClassContext{
		ClassName: "example.Owner",
		MethodSignaturesByDesc: map[string]string{
			class_context.MethodDescKey("choose", desc): "<T:Ljava/lang/Object;>(TT;TT;)TT;",
		},
	}
	receiver := NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass(ctx.ClassName))
	receiver.IsThis = true
	member := &JavaClassMember{Name: ctx.ClassName, Member: "choose", Description: desc, JavaType: mt}
	call := NewFunctionCallExpression(receiver, member, mt.FunctionType())
	call.Descriptor = desc
	call.FunctionName = "choose"
	call.ClassName = ctx.ClassName
	call.Arguments = []JavaValue{
		NewJavaLiteral("x", types.NewJavaClass("java.lang.String")),
		NewJavaLiteral(1, types.NewJavaClass("java.lang.Integer")),
	}
	got := call.inferredGenericMethodReturn(ctx)
	if got == nil {
		t.Fatal("bare-variable constraint solve did not produce a return type")
	}
	name, ok := types.ClassFQNOf(got)
	if !ok || name != "java.lang.Object" && name != "java.lang.Comparable" {
		t.Fatalf("constraint result = %v", got)
	}
}
