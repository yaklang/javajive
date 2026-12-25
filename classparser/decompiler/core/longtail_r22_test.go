package core

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestLongtailR22MethodRefGenericThisInheritedOwnerAndCovariantReturn(t *testing.T) {
	meta := map[string]callbinding.Class{
		"demo/ISet": {
			Name:            "demo/ISet",
			Public:          true,
			IsInterface:     true,
			MembersComplete: true,
			ParentsComplete: true,
			Parents:         []string{"java/lang/Iterable"},
			Signature:       "<V:Ljava/lang/Object;>Ljava/lang/Object;Ljava/lang/Iterable<TV;>;",
		},
		"demo/IGraph": {
			Name:            "demo/IGraph",
			Public:          true,
			IsInterface:     true,
			MembersComplete: true,
			ParentsComplete: true,
			Parents:         []string{"java/lang/Object"},
			Signature:       "<V:Ljava/lang/Object;E:Ljava/lang/Object;>Ljava/lang/Object;",
			Methods: []callbinding.Method{
				{Name: "out", Desc: "(Ljava/lang/Object;)Ldemo/ISet;", Signature: "(TV;)Ldemo/ISet<TV;>;", Public: true, Generic: true},
			},
		},
		"demo/IMap": {
			Name:            "demo/IMap",
			Public:          true,
			IsInterface:     true,
			MembersComplete: true,
			ParentsComplete: true,
			Parents:         []string{"java/lang/Object"},
			Signature:       "<K:Ljava/lang/Object;V:Ljava/lang/Object;>Ljava/lang/Object;",
			Methods: []callbinding.Method{
				{Name: "contains", Desc: "(Ljava/lang/Object;)Z", Signature: "(TK;)Z", Public: true, Generic: true},
			},
		},
		"demo/MyMap": {
			Name:            "demo/MyMap",
			Public:          true,
			MembersComplete: true,
			ParentsComplete: true,
			Parents:         []string{"java/lang/Object", "demo/IMap"},
			Signature:       "<K:Ljava/lang/Object;V:Ljava/lang/Object;>Ljava/lang/Object;Ldemo/IMap<TK;TV;>;",
		},
		"java/lang/Iterable": {Name: "java/lang/Iterable", Public: true, IsInterface: true, MembersComplete: true, ParentsComplete: true, Parents: []string{"java/lang/Object"}},
		"java/lang/Object":   {Name: "java/lang/Object", Public: true, MembersComplete: true, ParentsComplete: true},
	}

	mkCtx := func(cls, sig string, params []string, retain bool) *class_context.ClassContext {
		return &class_context.ClassContext{
			ClassName:            cls,
			ClassSig:             sig,
			TypeParams:           params,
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

	// Case 1: `this` of generic MyMap<K, V> targeting inherited interface IMap.contains(Object)Z.
	thisRef := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("demo.MyMap"))
	thisRef.IsThis = true
	implContains := &values.JavaClassMember{
		Name:        "demo/IMap",
		Member:      "contains",
		Description: "(Ljava/lang/Object;)Z",
		RefKind:     RefInvokeInterface,
	}
	actualPred := values.NewJavaLiteral("(Ljava/lang/Object;)Z", types.NewJavaClass("java.lang.invoke.MethodType"))
	ctxRetain1 := mkCtx("demo/MyMap", meta["demo/MyMap"].Signature, []string{"K", "V"}, true)
	ctxStrict1 := mkCtx("demo/MyMap", meta["demo/MyMap"].Signature, []string{"K", "V"}, false)

	got1 := methodRefErasedReceiver(ctxRetain1, implContains, actualPred, []values.JavaValue{thisRef})
	if cast, ok := got1[0].(*values.CastExpression); !ok || cast.TargetType.String(ctxRetain1) != "IMap" {
		t.Fatalf("expected raw IMap cast on inherited this::contains in RetainUnprovedSource, got %T %v", got1[0], got1[0])
	}
	if strict1 := methodRefErasedReceiver(ctxStrict1, implContains, actualPred, []values.JavaValue{thisRef}); strict1[0] != thisRef {
		t.Fatalf("Precision mode must not rewrite inherited this::contains receiver")
	}

	// Case 2: Covariant return widening IGraph<V, ?>::out returning ISet <: Iterable.
	graphRef := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewParameterizedType("demo.IGraph", []types.JavaType{
		types.NewJavaTypeVariable("V"),
		&types.JavaWildcardType{Variant: "?"},
	}))
	graphRef.Id.SetName("g")
	implOut := &values.JavaClassMember{
		Name:        "demo/IGraph",
		Member:      "out",
		Description: "(Ljava/lang/Object;)Ldemo/ISet;",
		RefKind:     RefInvokeInterface,
	}
	actualFn := values.NewJavaLiteral("(Ljava/lang/Object;)Ljava/lang/Iterable;", types.NewJavaClass("java.lang.invoke.MethodType"))
	ctxRetain2 := mkCtx("demo/Algorithms", "", []string{"V"}, true)
	ctxStrict2 := mkCtx("demo/Algorithms", "", []string{"V"}, false)

	got2 := methodRefErasedReceiver(ctxRetain2, implOut, actualFn, []values.JavaValue{graphRef})
	if cast, ok := got2[0].(*values.CastExpression); !ok || cast.TargetType.String(ctxRetain2) != "IGraph" {
		t.Fatalf("expected raw IGraph cast on covariant-return method ref in RetainUnprovedSource, got %T %v", got2[0], got2[0])
	}
	if strict2 := methodRefErasedReceiver(ctxStrict2, implOut, actualFn, []values.JavaValue{graphRef}); strict2[0] != graphRef {
		t.Fatalf("Precision mode must not rewrite covariant-return method ref receiver")
	}
}

func TestLongtailR22ConcatAdapterStampsOriginPC(t *testing.T) {
	arg := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.lang.String"))
	arg.Id.SetName("verb")
	recipe := values.NewJavaLiteral("prefix \u0001 suffix", types.NewJavaClass("java.lang.String"))
	req := CallSiteRequest{
		Identity:            IdentityMakeConcatWithConstants,
		CallSiteName:        "makeConcatWithConstants",
		CallSiteDescriptor:  "(Ljava/lang/String;)Ljava/lang/String;",
		StaticArgs:          []values.JavaValue{recipe},
		DynamicArgs:         []values.JavaValue{arg},
		TargetSourceVersion: 21,
		ClassMajor:          65,
		OriginPC:            317,
	}
	res := t18ConcatAdapter(req, &Decompiler{}, nil, types.NewJavaClass("java.lang.String"))
	if res.Status != "" {
		t.Fatalf("expected OK dispatch status, got %q (%s)", res.Status, res.Reason)
	}
	cv, ok := res.Value.(*values.CustomValue)
	if !ok || cv == nil || !cv.HasOriginPC || cv.OriginPC != 317 || cv.Flag != "concat" {
		t.Fatalf("expected concat CustomValue with OriginPC=317, got %#v", res.Value)
	}
}
