package values

import (
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestSameClassMethodParamTypeExcludesCalleeMethodFormals(t *testing.T) {
	ctx := &class_context.ClassContext{
		ClassName:       "sample.Pipeline",
		ClassSig:        "<A:Ljava/lang/Object;>Ljava/lang/Object;",
		ClassTypeParams: []string{"A"},
		TypeParams:      []string{"A", "G", "B"},
		MethodSignatures: map[string]string{
			"fold/1":           "<B:Ljava/lang/Object;>(TB;)TB;",
			"takeClassParam/1": "(TA;)V",
		},
	}
	thisRef := NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("sample.Pipeline"))
	thisRef.IsThis = true
	arg := NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.lang.Object"))

	foldCall := &FunctionCallExpression{
		Object:       thisRef,
		ClassName:    "sample.Pipeline",
		FunctionName: "fold",
		Descriptor:   "(Ljava/lang/Object;)Ljava/lang/Object;",
		Arguments:    []JavaValue{arg},
	}
	if got := foldCall.sameClassMethodParamType(0, ctx); got != nil {
		t.Fatalf("callee method formal B collided with caller B: got %v", got)
	}

	classParamCall := &FunctionCallExpression{
		Object:       thisRef,
		ClassName:    "sample.Pipeline",
		FunctionName: "takeClassParam",
		Descriptor:   "(Ljava/lang/Object;)V",
		Arguments:    []JavaValue{arg},
	}
	if got := classParamCall.sameClassMethodParamType(0, ctx); got == nil || got.String(ctx) != "A" {
		t.Fatalf("class formal A should still resolve, got %v", got)
	}
}

func TestWildcardObjectParamRawCastUsesSiblingCtorWhenRetained(t *testing.T) {
	wildArg := NewJavaRef(utils.NewRootVariableId(), nil, types.NewParameterizedType("sample.Predicate", []types.JavaType{
		&types.JavaWildcardType{Variant: "super", Bound: types.NewJavaTypeVariable("T")},
	}))
	ctor := &FunctionCallExpression{
		ClassName:       "sample.FilterDesc",
		FunctionName:    "<init>",
		Descriptor:      "(Lsample/Predicate;)V",
		IsSpecialInvoke: true,
		Arguments:       []JavaValue{wildArg},
	}
	makeCtx := func(retained bool) *class_context.ClassContext {
		return &class_context.ClassContext{
			RetainUnprovedSource: retained,
			ClassName:            "sample.Caller",
			TypeParams:           []string{"T"},
			SiblingCtorSig: func(owner string, arity int) (string, bool) {
				if owner == "sample/FilterDesc" && arity == 1 {
					return "(Lsample/Predicate<Ljava/lang/Object;>;)V", true
				}
				return "", false
			},
		}
	}
	if got := ctor.wildcardObjectParamRawCast(0, makeCtx(true)); got != "Predicate" {
		t.Fatalf("RetainUnprovedSource=true got %q, want \"Predicate\"", got)
	}
	if got := ctor.wildcardObjectParamRawCast(0, makeCtx(false)); got != "" {
		t.Fatalf("Precision mode (RetainUnprovedSource=false) must remain invariant, got %q", got)
	}
}

func TestRetainedErasedStaticFactoryArgBridgeAndStrictGating(t *testing.T) {
	metadata := map[string]callbinding.Class{
		"sample/Box": {
			Name:            "sample/Box",
			Signature:       "<T:Ljava/lang/Object;>Ljava/lang/Object;",
			ParentsComplete: true,
			MembersComplete: true,
			Methods: []callbinding.Method{
				{
					Name:      "of",
					Desc:      "(Ljava/lang/Object;)Lsample/Box;",
					Signature: "<X:Ljava/lang/Object;>(TX;)Lsample/Box<TX;>;",
					Static:    true,
					Public:    true,
					Generic:   true,
				},
			},
		},
		"sample/Consumer": {
			Name:            "sample/Consumer",
			Signature:       "<V:Ljava/lang/Object;>Ljava/lang/Object;",
			ParentsComplete: true,
			MembersComplete: true,
			Methods: []callbinding.Method{
				{
					Name:      "accept",
					Desc:      "(Lsample/Box;)V",
					Signature: "(Lsample/Box<TV;>;)V",
					Public:    true,
					Generic:   true,
				},
			},
		},
	}
	makeCtx := func(retained bool) *class_context.ClassContext {
		return &class_context.ClassContext{
			RetainUnprovedSource: retained,
			TypeParams:           []string{"V"},
			InvocationMetadata: func(n string) (callbinding.Class, bool) {
				c, ok := metadata[n]
				return c, ok
			},
			SiblingClassSig: func(n string) (string, map[string]string, bool) {
				c, ok := metadata[n]
				if !ok {
					return "", nil, false
				}
				m := map[string]string{}
				for _, meth := range c.Methods {
					m[class_context.MethodDescKey(meth.Name, meth.Desc)] = meth.Signature
				}
				return c.Signature, m, true
			},
		}
	}
	objArg := NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.lang.Object"))
	factoryCall := &FunctionCallExpression{
		ClassName:    "sample.Box",
		FunctionName: "of",
		Descriptor:   "(Ljava/lang/Object;)Lsample/Box;",
		IsStatic:     true,
		Kind:         InvokeStatic,
		Arguments:    []JavaValue{objArg},
	}
	recv := NewJavaRef(utils.NewRootVariableId(), nil, types.NewParameterizedType("sample.Consumer", []types.JavaType{
		types.NewJavaTypeVariable("V"),
	}))
	outer := &FunctionCallExpression{
		Object:       recv,
		ClassName:    "sample.Consumer",
		FunctionName: "accept",
		Descriptor:   "(Lsample/Box;)V",
		Kind:         InvokeVirtual,
		Arguments:    []JavaValue{factoryCall},
	}
	formal := types.NewParameterizedType("sample.Box", []types.JavaType{types.NewJavaTypeVariable("V")})

	wrap, raw := outer.retainedErasedStaticFactoryArgBridge(0, formal, true, factoryCall, makeCtx(true))
	if wrap != "Box<V>" || raw != "Box" {
		t.Fatalf("RetainUnprovedSource=true got (%q, %q), want (\"Box<V>\", \"Box\")", wrap, raw)
	}
	if w, r := outer.retainedErasedStaticFactoryArgBridge(0, formal, true, factoryCall, makeCtx(false)); w != "" || r != "" {
		t.Fatalf("Precision mode must remain invariant, got (%q, %q)", w, r)
	}
}

func TestRetainedErasedStaticFactoryChainArgBridgeAndStrictGating(t *testing.T) {
	metadata := map[string]callbinding.Class{
		"sample/Node": {
			Name:            "sample/Node",
			Signature:       "<K:Ljava/lang/Object;V:Ljava/lang/Object;>Ljava/lang/Object;",
			ParentsComplete: true,
			MembersComplete: true,
			Methods: []callbinding.Method{
				{
					Name:      "empty",
					Desc:      "()Lsample/Node;",
					Signature: "<A:Ljava/lang/Object;B:Ljava/lang/Object;>()Lsample/Node<TA;TB;>;",
					Static:    true,
					Public:    true,
					Generic:   true,
				},
				{
					Name:      "assoc",
					Desc:      "(Ljava/lang/Object;Ljava/lang/Object;)Lsample/Node;",
					Signature: "(TK;TV;)Lsample/Node<TK;TV;>;",
					Public:    true,
					Generic:   true,
				},
			},
		},
		"sample/Holder": {
			Name:            "sample/Holder",
			Signature:       "<K:Ljava/lang/Object;V:Ljava/lang/Object;>Ljava/lang/Object;",
			ParentsComplete: true,
			MembersComplete: true,
			Methods: []callbinding.Method{
				{
					Name:      "putNode",
					Desc:      "(Lsample/Node;)V",
					Signature: "(Lsample/Node<TK;TV;>;)V",
					Public:    true,
					Generic:   true,
				},
			},
		},
	}
	makeCtx := func(retained bool) *class_context.ClassContext {
		return &class_context.ClassContext{
			RetainUnprovedSource: retained,
			TypeParams:           []string{"K", "V"},
			InvocationMetadata: func(n string) (callbinding.Class, bool) {
				c, ok := metadata[n]
				return c, ok
			},
			SiblingClassSig: func(n string) (string, map[string]string, bool) {
				c, ok := metadata[n]
				if !ok {
					return "", nil, false
				}
				m := map[string]string{}
				for _, meth := range c.Methods {
					m[class_context.MethodDescKey(meth.Name, meth.Desc)] = meth.Signature
				}
				return c.Signature, m, true
			},
		}
	}
	emptyCall := &FunctionCallExpression{
		ClassName:    "sample.Node",
		FunctionName: "empty",
		Descriptor:   "()Lsample/Node;",
		IsStatic:     true,
		Kind:         InvokeStatic,
	}
	chainCall := &FunctionCallExpression{
		Object:       emptyCall,
		ClassName:    "sample.Node",
		FunctionName: "assoc",
		Descriptor:   "(Ljava/lang/Object;Ljava/lang/Object;)Lsample/Node;",
		Kind:         InvokeVirtual,
		Arguments: []JavaValue{
			NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.lang.Object")),
			NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.lang.Object")),
		},
	}
	recv := NewJavaRef(utils.NewRootVariableId(), nil, types.NewParameterizedType("sample.Holder", []types.JavaType{
		types.NewJavaTypeVariable("K"),
		types.NewJavaTypeVariable("V"),
	}))
	outer := &FunctionCallExpression{
		Object:       recv,
		ClassName:    "sample.Holder",
		FunctionName: "putNode",
		Descriptor:   "(Lsample/Node;)V",
		Kind:         InvokeVirtual,
		Arguments:    []JavaValue{chainCall},
	}
	formal := types.NewParameterizedType("sample.Node", []types.JavaType{
		types.NewJavaTypeVariable("K"),
		types.NewJavaTypeVariable("V"),
	})

	wrap, raw := outer.retainedErasedStaticFactoryChainArgBridge(0, formal, true, chainCall, makeCtx(true))
	if wrap != "Node<K, V>" || raw != "Node" {
		t.Fatalf("RetainUnprovedSource=true got (%q, %q), want (\"Node<K, V>\", \"Node\")", wrap, raw)
	}
	if w, r := outer.retainedErasedStaticFactoryChainArgBridge(0, formal, true, chainCall, makeCtx(false)); w != "" || r != "" {
		t.Fatalf("Precision mode must remain invariant, got (%q, %q)", w, r)
	}
}

func TestRetainedBoundedMethodTypeVarArgCastAndStrictGating(t *testing.T) {
	metadata := map[string]callbinding.Class{
		"sample/Table": {
			Name:            "sample/Table",
			Signature:       "<K:Ljava/lang/Object;V:Ljava/lang/Object;>Ljava/lang/Object;",
			ParentsComplete: true,
			MembersComplete: true,
			Methods: []callbinding.Method{
				{
					Name:      "lookup",
					Desc:      "(Ljava/lang/Object;)Ljava/lang/Object;",
					Signature: "<M:TK;>(TM;)TV;",
					Public:    true,
					Generic:   true,
				},
			},
		},
	}
	makeCtx := func(retained bool) *class_context.ClassContext {
		return &class_context.ClassContext{
			RetainUnprovedSource: retained,
			ClassName:            "sample.Table",
			ClassSig:             "<K:Ljava/lang/Object;V:Ljava/lang/Object;>Ljava/lang/Object;",
			ClassTypeParams:      []string{"K", "V"},
			TypeParams:           []string{"K", "V"},
			InvocationMetadata: func(n string) (callbinding.Class, bool) {
				c, ok := metadata[n]
				return c, ok
			},
			SiblingClassSig: func(n string) (string, map[string]string, bool) {
				c, ok := metadata[n]
				if !ok {
					return "", nil, false
				}
				m := map[string]string{}
				for _, meth := range c.Methods {
					m[class_context.MethodDescKey(meth.Name, meth.Desc)] = meth.Signature
				}
				return c.Signature, m, true
			},
		}
	}
	thisRef := NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("sample.Table"))
	thisRef.IsThis = true
	objArg := NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.lang.Object"))
	call := &FunctionCallExpression{
		Object:       thisRef,
		ClassName:    "sample.Table",
		FunctionName: "lookup",
		Descriptor:   "(Ljava/lang/Object;)Ljava/lang/Object;",
		Kind:         InvokeVirtual,
		Arguments:    []JavaValue{objArg},
	}
	if got := call.retainedBoundedMethodTypeVarArgCast(0, objArg, makeCtx(true)); got != "K" {
		t.Fatalf("RetainUnprovedSource=true got %q, want \"K\"", got)
	}
	if got := call.retainedBoundedMethodTypeVarArgCast(0, objArg, makeCtx(false)); got != "" {
		t.Fatalf("Precision mode must remain invariant, got %q", got)
	}
}

func TestRetainedParameterizedOverloadPinCastAndStrictGating(t *testing.T) {
	metadata := map[string]callbinding.Class{
		"sample/Seq": {
			Name:            "sample/Seq",
			Signature:       "<E:Ljava/lang/Object;>Ljava/lang/Object;",
			Public:          true,
			IsInterface:     true,
			ParentsComplete: true,
			MembersComplete: true,
		},
		"java/lang/Object": {
			Name:            "java/lang/Object",
			Public:          true,
			ParentsComplete: true,
			MembersComplete: true,
		},
		"sample/AbstractSeq": {
			Name:            "sample/AbstractSeq",
			Signature:       "<E:Ljava/lang/Object;>Ljava/lang/Object;Lsample/Seq<TE;>;",
			Parents:         []string{"java/lang/Object", "sample/Seq"},
			Public:          true,
			ParentsComplete: true,
			MembersComplete: true,
		},
		"sample/Builder": {
			Name:            "sample/Builder",
			Signature:       "<E:Ljava/lang/Object;>Ljava/lang/Object;",
			Public:          true,
			ParentsComplete: true,
			MembersComplete: true,
			Methods: []callbinding.Method{
				{
					Name:      "addAll",
					Desc:      "(Lsample/Seq;)Lsample/Builder;",
					Signature: "(Lsample/Seq<TE;>;)Lsample/Builder<TE;>;",
					Public:    true,
					Generic:   true,
				},
				{
					Name:      "addAll",
					Desc:      "(Ljava/lang/Iterable;)Lsample/Builder;",
					Signature: "(Ljava/lang/Iterable<TE;>;)Lsample/Builder<TE;>;",
					Public:    true,
					Generic:   true,
				},
			},
		},
	}
	makeCtx := func(retained bool) *class_context.ClassContext {
		return &class_context.ClassContext{
			RetainUnprovedSource: retained,
			ClassName:            "sample.AbstractSeq",
			ClassSig:             metadata["sample/AbstractSeq"].Signature,
			ClassTypeParams:      []string{"E"},
			TypeParams:           []string{"E"},
			InvocationMetadata: func(n string) (callbinding.Class, bool) {
				c, ok := metadata[n]
				return c, ok
			},
			SiblingClassSig: func(n string) (string, map[string]string, bool) {
				c, ok := metadata[n]
				if !ok {
					return "", nil, false
				}
				m := map[string]string{}
				for _, meth := range c.Methods {
					m[class_context.MethodDescKey(meth.Name, meth.Desc)] = meth.Signature
				}
				return c.Signature, m, true
			},
		}
	}
	thisRef := NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("sample.AbstractSeq"))
	thisRef.IsThis = true
	builderRecv := NewJavaRef(utils.NewRootVariableId(), nil, types.NewParameterizedType("sample.Builder", []types.JavaType{
		types.NewJavaTypeVariable("E"),
	}))
	call := &FunctionCallExpression{
		Object:       builderRecv,
		ClassName:    "sample.Builder",
		FunctionName: "addAll",
		Descriptor:   "(Lsample/Seq;)Lsample/Builder;",
		Kind:         InvokeVirtual,
		Arguments:    []JavaValue{thisRef},
	}
	param := types.NewJavaClass("sample.Seq")
	if got := call.retainedParameterizedOverloadPinCast(0, param, makeCtx(true)); got != "Seq<E>" {
		t.Fatalf("RetainUnprovedSource=true got %q, want \"Seq<E>\"", got)
	}
	if got := call.retainedParameterizedOverloadPinCast(0, param, makeCtx(false)); got != "" {
		t.Fatalf("Precision mode must remain invariant, got %q", got)
	}
}

func TestRetainedEnclosingThisFieldNotShadowedByRawSiblingFieldSig(t *testing.T) {
	parentCtx := &class_context.ClassContext{
		ClassName:       "sample.Outer",
		ClassTypeParams: []string{"A", "B"},
	}
	makeCtx := func(retained bool) *class_context.ClassContext {
		return &class_context.ClassContext{
			RetainUnprovedSource: retained,
			ClassName:            "sample.Outer$Inner",
			TypeParams:           []string{"A", "B"},
			SourceLexicalParent:  parentCtx,
			SiblingClassSig: func(name string) (string, map[string]string, bool) {
				if name == "sample/Outer$Inner" {
					return "Ljava/lang/Object;", nil, true
				}
				return "", nil, false
			},
			// Mirrors buildSiblingFieldSig returning raw descriptor for synthetic this$0.
			SiblingFieldSig: func(owner, field string) (string, bool) {
				if owner == "sample/Outer$Inner" && field == "this$0" {
					return "Lsample/Outer;", true
				}
				return "", false
			},
		}
	}
	thisRef := NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("sample.Outer$Inner"))
	thisRef.IsThis = true
	this0 := NewRefMember(thisRef, "this$0", types.NewJavaClass("sample.Outer"))

	gotRetained := recoverParameterizedFieldReceiver(makeCtx(true), this0)
	if gotRetained == nil || !strings.Contains(gotRetained.String(makeCtx(true)), "Outer<A, B>") {
		t.Fatalf("RetainUnprovedSource=true expected Outer<A, B>, got %v", gotRetained)
	}
	gotStrict := recoverParameterizedFieldReceiver(makeCtx(false), this0)
	if gotStrict != nil {
		if _, isParam := types.AsParameterizedType(gotStrict); isParam {
			t.Fatalf("Precision mode must not synthesize enclosing parameterization, got %v", gotStrict)
		}
	}
}
