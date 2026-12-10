package values

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestSuperNonCtorNullOmitsObjectCastUnlessCompeting(t *testing.T) {
	thisRef := NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("example.Sub"))
	thisRef.IsThis = true
	arg0 := NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.lang.String"))
	arg0.Id.SetName("t")
	nullArg := NewOriginalNullLiteral(10)
	desc := "(Ljava/lang/String;Ljava/lang/Object;)Ljava/lang/Object;"
	ft := types.NewJavaFuncType(desc, []types.JavaType{types.NewJavaClass("java.lang.String"), types.NewJavaClass("java.lang.Object")}, types.NewJavaClass("java.lang.Object"))

	mkCall := func(name string) *FunctionCallExpression {
		return &FunctionCallExpression{
			Object:          thisRef,
			ClassName:       "example/Base",
			FunctionName:    name,
			Descriptor:      desc,
			Kind:            InvokeSpecial,
			IsSpecialInvoke: true,
			FuncType:        ft,
			Arguments:       []JavaValue{arg0, nullArg},
		}
	}

	// Unknown superclass family: non-constructor super.visit(t, null) omits (Object).
	unknownCtx := &class_context.ClassContext{ClassName: "example/Sub", RetainUnprovedSource: true}
	if got := mkCall("visit").witnessDescriptorArgCast(1, nullArg, unknownCtx); got != "" {
		t.Fatalf("unknown super.visit null cast = %q, want empty", got)
	}
	if !unknownCtx.OverloadFamilyUnproven {
		t.Fatal("unknown super.visit must still record OverloadFamilyUnproven for Precision mode")
	}

	// Competing same-arity overload on superclass: must still pin (Object).
	competeCtx := &class_context.ClassContext{
		ClassName:            "example/Sub",
		RetainUnprovedSource: true,
		InvocationMetadata: func(name string) (callbinding.Class, bool) {
			if name == "example/Base" {
				return callbinding.Class{
					Name: "example/Base", MembersComplete: true, ParentsComplete: true,
					Methods: []callbinding.Method{
						{Name: "visit", Desc: desc},
						{Name: "visit", Desc: "(Ljava/lang/String;Ljava/lang/Integer;)Ljava/lang/Object;"},
					},
				}, true
			}
			return callbinding.Class{}, false
		},
	}
	if got := mkCall("visit").witnessDescriptorArgCast(1, nullArg, competeCtx); got != "Object" {
		t.Fatalf("competing super.visit null cast = %q, want Object", got)
	}

	// Constructor <init>(t, null) still preserves (Object) pin when unknown.
	ctorCtx := &class_context.ClassContext{ClassName: "example/Sub", RetainUnprovedSource: true}
	if got := mkCall("<init>").witnessDescriptorArgCast(1, nullArg, ctorCtx); got != "Object" {
		t.Fatalf("unknown super <init> null cast = %q, want Object", got)
	}
}

func TestStaticJDKInferenceFormalsIncludeCompletableFutureOptionalObjects(t *testing.T) {
	ctx := &class_context.ClassContext{RetainUnprovedSource: true}
	nullArg := NewOriginalNullLiteral(5)
	cases := []struct {
		owner, name, desc string
		argIdx            int
		wantCast          string
	}{
		{"java/util/concurrent/CompletableFuture", "completedFuture", "(Ljava/lang/Object;)Ljava/util/concurrent/CompletableFuture;", 0, ""},
		{"java/util/concurrent/CompletableFuture", "completedStage", "(Ljava/lang/Object;)Ljava/util/concurrent/CompletionStage;", 0, ""},
		{"java/util/Optional", "of", "(Ljava/lang/Object;)Ljava/util/Optional;", 0, ""},
		{"java/util/Optional", "ofNullable", "(Ljava/lang/Object;)Ljava/util/Optional;", 0, ""},
		{"java/util/Objects", "requireNonNullElse", "(Ljava/lang/Object;Ljava/lang/Object;)Ljava/lang/Object;", 0, ""},
		{"java/util/Objects", "requireNonNullElse", "(Ljava/lang/Object;Ljava/lang/Object;)Ljava/lang/Object;", 1, ""},
		{"java/util/Objects", "requireNonNullElseGet", "(Ljava/lang/Object;Ljava/util/function/Supplier;)Ljava/lang/Object;", 0, ""},
		{"java/util/Objects", "requireNonNullElseGet", "(Ljava/lang/Object;Ljava/util/function/Supplier;)Ljava/lang/Object;", 1, "Supplier"},
	}
	for _, tc := range cases {
		ft, err := types.ParseMethodDescriptor(tc.desc)
		if err != nil {
			t.Fatal(err)
		}
		args := make([]JavaValue, len(ft.FunctionType().ParamTypes))
		for i := range args {
			args[i] = nullArg
		}
		call := &FunctionCallExpression{
			Object:       NewJavaClassValue(types.NewJavaClass(tc.owner)),
			ClassName:    tc.owner,
			FunctionName: tc.name,
			Descriptor:   tc.desc,
			IsStatic:     true,
			Kind:         InvokeStatic,
			FuncType:     ft.FunctionType(),
			Arguments:    args,
		}
		if got := call.witnessDescriptorArgCast(tc.argIdx, nullArg, ctx); got != tc.wantCast {
			t.Fatalf("%s.%s arg %d cast = %q, want %q", tc.owner, tc.name, tc.argIdx, got, tc.wantCast)
		}
	}
}
