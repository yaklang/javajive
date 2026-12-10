package values

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestJLS151226RawArgErasesInferredGenericMethodReturn(t *testing.T) {
	ctx := &class_context.ClassContext{
		ClassName:            "example/Helper",
		ClassSig:             "Ljava/lang/Object;",
		CurrentMethodSig:     "<A::Ljava/lang/annotation/Annotation;>(Ljava/lang/Class<TA;>;)TA;",
		CurrentMethodDesc:    "(Ljava/lang/Class;)Ljava/lang/annotation/Annotation;",
		TypeParams:           []string{"A"},
		RetainUnprovedSource: true,
		SiblingClassSig: func(internal string) (string, map[string]string, bool) {
			switch internal {
			case "example/Helper":
				return "Ljava/lang/Object;", map[string]string{
					class_context.MethodDescKey("find", "(Ljava/lang/Class;Ljava/util/Set;)Ljava/lang/Object;"): "<A:Ljava/lang/Object;>(Ljava/lang/Class<TA;>;Ljava/util/Set<Ljava/lang/annotation/Annotation;>;)TA;",
				}, true
			case "java/util/HashSet":
				return "<E:Ljava/lang/Object;>Ljava/util/AbstractSet<TE;>;Ljava/util/Set<TE;>;", nil, true
			case "example/ConcreteAnnotationSet":
				return "Ljava/util/HashSet<Ljava/lang/annotation/Annotation;>;", nil, true
			}
			return "", nil, false
		},
		InvocationMetadata: func(internal string) (callbinding.Class, bool) {
			switch internal {
			case "example/Helper":
				return callbinding.Class{
					Name: "example/Helper", MembersComplete: true, ParentsComplete: true,
					Methods: []callbinding.Method{{
						Name: "find", Desc: "(Ljava/lang/Class;Ljava/util/Set;)Ljava/lang/Object;",
						Static: true, Generic: true,
						Signature: "<A:Ljava/lang/Object;>(Ljava/lang/Class<TA;>;Ljava/util/Set<Ljava/lang/annotation/Annotation;>;)TA;",
					}},
				}, true
			case "java/util/HashSet":
				return callbinding.Class{Name: "java/util/HashSet", MembersComplete: true, ParentsComplete: true}, true
			case "example/ConcreteAnnotationSet":
				return callbinding.Class{Name: "example/ConcreteAnnotationSet", MembersComplete: true, ParentsComplete: true}, true
			}
			return callbinding.Class{}, false
		},
	}

	clsType := types.NewParameterizedType("java.lang.Class", []types.JavaType{types.NewJavaTypeVariable("A")})
	clsRef := NewJavaRef(utils.NewRootVariableId(), nil, clsType)
	clsRef.Id.SetName("cls")

	mkCall := func(setArg JavaValue) *FunctionCallExpression {
		desc := "(Ljava/lang/Class;Ljava/util/Set;)Ljava/lang/Object;"
		return &FunctionCallExpression{
			Object:       NewJavaClassValue(types.NewJavaClass("example.Helper")),
			ClassName:    "example/Helper",
			FunctionName: "find",
			Descriptor:   desc,
			IsStatic:     true,
			Kind:         InvokeStatic,
			FuncType:     types.NewJavaFuncType(desc, []types.JavaType{types.NewJavaClass("java.lang.Class"), types.NewJavaClass("java.util.Set")}, types.NewJavaClass("java.lang.Object")),
			Arguments:    []JavaValue{clsRef, setArg},
		}
	}

	// Parameterized Set<Annotation> preserves inferred return type A.
	paramSet := NewJavaRef(utils.NewRootVariableId(), nil, types.NewParameterizedType("java.util.Set", []types.JavaType{types.NewJavaClass("java.lang.annotation.Annotation")}))
	if got := mkCall(paramSet).inferredGenericMethodReturn(ctx); got == nil || got.String(ctx) != "A" {
		t.Fatalf("parameterized argument return = %v, want A", got)
	}

	// Raw Set triggers JLS 15.12.2.6 unchecked conversion and erases return type.
	rawSet := NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.util.Set"))
	if got := mkCall(rawSet).inferredGenericMethodReturn(ctx); got != nil {
		t.Fatalf("raw Set argument must erase return type, got %v", got)
	}

	// Raw HashSet subtype also triggers JLS 15.12.2.6 unchecked conversion.
	rawHashSet := NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.util.HashSet"))
	if got := mkCall(rawHashSet).inferredGenericMethodReturn(ctx); got != nil {
		t.Fatalf("raw HashSet argument must erase return type, got %v", got)
	}

	// Non-generic subclass does NOT trigger unchecked conversion.
	concreteSet := NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("example.ConcreteAnnotationSet"))
	if got := mkCall(concreteSet).inferredGenericMethodReturn(ctx); got == nil || got.String(ctx) != "A" {
		t.Fatalf("non-generic subclass must keep inferred return A, got %v", got)
	}
}
