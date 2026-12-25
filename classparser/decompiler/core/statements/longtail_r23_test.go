package statements

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestRetainedErasedStaticFactoryReturnProjectsSubtypeAndRespectsStrictMode(t *testing.T) {
	metadata := map[string]callbinding.Class{
		"sample/BaseNode": {
			Name:            "sample/BaseNode",
			Signature:       "<K:Ljava/lang/Object;V:Ljava/lang/Object;>Ljava/lang/Object;",
			ParentsComplete: true,
			MembersComplete: true,
		},
		"sample/SubNode": {
			Name:            "sample/SubNode",
			Signature:       "<K:Ljava/lang/Object;V:Ljava/lang/Object;>Lsample/BaseNode<TK;TV;>;",
			Parents:         []string{"sample/BaseNode"},
			ParentsComplete: true,
			MembersComplete: true,
			Methods: []callbinding.Method{
				{
					Name:      "create",
					Desc:      "(Ljava/lang/Object;Ljava/lang/Object;)Lsample/SubNode;",
					Signature: "<A:Ljava/lang/Object;B:Ljava/lang/Object;>(TA;TB;)Lsample/SubNode<TA;TB;>;",
					Static:    true,
					Public:    true,
					Generic:   true,
				},
			},
		},
	}
	target := types.NewParameterizedType("sample.BaseNode", []types.JavaType{
		types.NewJavaTypeVariable("K"),
		types.NewJavaTypeVariable("V"),
	})
	makeCtx := func(retained bool) *class_context.ClassContext {
		return &class_context.ClassContext{
			RetainUnprovedSource: retained,
			TypeParams:           []string{"K", "V"},
			FunctionType:         &types.JavaFuncType{ReturnType: target},
			CurrentMethodDesc:    "()Lsample/BaseNode;",
			InvocationMetadata: func(name string) (callbinding.Class, bool) {
				c, ok := metadata[name]
				return c, ok
			},
			SiblingClassSig: func(name string) (string, map[string]string, bool) {
				c, ok := metadata[name]
				if !ok {
					return "", nil, false
				}
				sigs := map[string]string{}
				for _, m := range c.Methods {
					sigs[class_context.MethodDescKey(m.Name, m.Desc)] = m.Signature
				}
				return c.Signature, sigs, true
			},
		}
	}
	objK := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.lang.Object"))
	objV := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.lang.Object"))
	call := &values.FunctionCallExpression{
		ClassName:    "sample.SubNode",
		FunctionName: "create",
		Descriptor:   "(Ljava/lang/Object;Ljava/lang/Object;)Lsample/SubNode;",
		IsStatic:     true,
		Kind:         values.InvokeStatic,
		Arguments:    []values.JavaValue{objK, objV},
	}
	if !retainedErasedStaticFactoryReturn(makeCtx(true), call) {
		t.Fatal("expected retainedErasedStaticFactoryReturn to project SubNode<A,B> onto BaseNode<K,V>")
	}
	if retainedErasedStaticFactoryReturn(makeCtx(false), call) {
		t.Fatal("Precision mode (RetainUnprovedSource=false) must not activate retainedErasedStaticFactoryReturn")
	}
}

func TestWildcardObjectReturnRawBridgeNonThisLocalRefAndStrictGating(t *testing.T) {
	retType := types.NewParameterizedType("sample.Mapper", []types.JavaType{
		types.NewJavaTypeVariable("S"),
		types.NewJavaClass("java.lang.Object"),
	})
	wildType := types.NewParameterizedType("sample.Mapper", []types.JavaType{
		&types.JavaWildcardType{Variant: "super", Bound: types.NewJavaTypeVariable("S")},
		&types.JavaWildcardType{Variant: "extends", Bound: types.NewJavaClass("java.lang.Object")},
	})
	localRef := values.NewJavaRef(utils.NewRootVariableId(), nil, wildType)
	thisRef := values.NewJavaRef(utils.NewRootVariableId(), nil, wildType)
	thisRef.IsThis = true

	makeCtx := func(retained bool) *class_context.ClassContext {
		return &class_context.ClassContext{
			RetainUnprovedSource: retained,
			TypeParams:           []string{"S"},
			FunctionType:         &types.JavaFuncType{ReturnType: retType},
		}
	}

	bridge, target := wildcardObjectReturnRawBridge(makeCtx(true), localRef)
	if bridge != "Mapper" || target != "Mapper<S, Object>" {
		t.Fatalf("RetainUnprovedSource=true got (%q, %q), want (\"Mapper\", \"Mapper<S, Object>\")", bridge, target)
	}
	if b, tgt := wildcardObjectReturnRawBridge(makeCtx(true), thisRef); b != "" || tgt != "" {
		t.Fatalf("this ref must not trigger wildcardObjectReturnRawBridge, got (%q, %q)", b, tgt)
	}
	if b, tgt := wildcardObjectReturnRawBridge(makeCtx(false), localRef); b != "" || tgt != "" {
		t.Fatalf("Precision mode (RetainUnprovedSource=false) must remain invariant, got (%q, %q)", b, tgt)
	}
}
