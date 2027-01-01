package values

import (
	"context"
	"reflect"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	"github.com/yaklang/javajive/internal/workbudget"
)

func TestLongtailR29InvocationMethodSigLookupZeroMapEquivalence(t *testing.T) {
	classes := map[string]callbinding.Class{
		"demo/Child": {
			Name:            "demo/Child",
			Signature:       "<E:Ljava/lang/Object;>Ldemo/Parent<TE;Ljava/lang/String;>;",
			MembersComplete: true,
			ParentsComplete: true,
			Methods: []callbinding.Method{
				{Name: "localOnly", Desc: "(Ljava/lang/Object;)Ljava/lang/Object;", Signature: "(TE;)TE;"},
				{Name: "erasedOverride", Desc: "(Ljava/lang/Object;)V", Signature: ""},
			},
		},
		"demo/Parent": {
			Name:            "demo/Parent",
			Signature:       "<A:Ljava/lang/Object;B:Ljava/lang/Object;>Ljava/lang/Object;",
			MembersComplete: true,
			ParentsComplete: true,
			Methods: []callbinding.Method{
				{Name: "pair", Desc: "(Ljava/lang/Object;)Ljava/lang/Object;", Signature: "(TA;)TB;"},
				{Name: "erasedOverride", Desc: "(Ljava/lang/Object;)V", Signature: "(TA;)V"},
				{Name: "poly", Desc: "(Ljava/lang/Object;)Ljava/lang/Object;", Signature: "<R:Ljava/lang/Object;>(TA;)TR;"},
			},
		},
	}

	makeCtx := func(maxEdges int64) *class_context.ClassContext {
		var wb *workbudget.Budget
		if maxEdges > 0 {
			wb = workbudget.New(context.Background(), workbudget.Limits{MaxGraphEdges: maxEdges})
		}
		return &class_context.ClassContext{
			Work: wb,
			InvocationMetadata: func(name string) (callbinding.Class, bool) {
				cl, ok := classes[name]
				return cl, ok
			},
		}
	}

	recvArgs := []types.JavaType{types.NewJavaClass("java.lang.Integer")}
	for _, tc := range []struct {
		method string
		desc   string
		argc   int
	}{
		{"localOnly", "(Ljava/lang/Object;)Ljava/lang/Object;", 1},
		{"pair", "(Ljava/lang/Object;)Ljava/lang/Object;", 1},
		{"erasedOverride", "(Ljava/lang/Object;)V", 1},
		{"poly", "(Ljava/lang/Object;)Ljava/lang/Object;", 1},
		{"missing", "()V", 0},
	} {
		ctxWant := makeCtx(0)
		var wantDeclSig string
		wantParams, wantRet, wantFormals := types.ResolveInstantiatedSignatureWithDeclaration(
			ctxWant,
			func(n string) (string, map[string]string, bool) { return invocationSignatureEvidence(ctxWant, n) },
			"demo.Child", recvArgs, tc.method, tc.desc, tc.argc,
			func(sig string, _ map[string]types.JavaType) { wantDeclSig = sig },
		)

		ctxGot := makeCtx(0)
		var gotDeclSig string
		gotParams, gotRet, gotFormals := types.ResolveInstantiatedSignatureWithDeclarationLookup(
			ctxGot,
			invocationMethodSigLookup(ctxGot, tc.method, tc.desc, tc.argc),
			"demo.Child", recvArgs, tc.method, tc.desc, tc.argc,
			func(sig string, _ map[string]types.JavaType) { gotDeclSig = sig },
		)

		if !reflect.DeepEqual(gotParams, wantParams) || !reflect.DeepEqual(gotRet, wantRet) || !reflect.DeepEqual(gotFormals, wantFormals) || gotDeclSig != wantDeclSig {
			t.Fatalf("%s%s: lookup=(%v, %v, %v, %q) != map=(%v, %v, %v, %q)",
				tc.method, tc.desc, gotParams, gotRet, gotFormals, gotDeclSig, wantParams, wantRet, wantFormals, wantDeclSig)
		}
	}

	// SiblingClassSig arity-keyed fallback with competing same-arity overload detection.
	sibCtx := makeCtx(0)
	sibCtx.SiblingClassSig = func(name string) (string, map[string]string, bool) {
		if name == "demo/Child" {
			return "<E:Ljava/lang/Object;>Ldemo/Parent<TE;Ljava/lang/String;>;", map[string]string{
				class_context.MethodSigKey("pair", 1):        "(D)D",
				class_context.MethodDescKey("pair", "(D)D"):  "(D)D",
				class_context.MethodSigKey("arityUnique", 1): "(TE;)TE;",
			}, true
		}
		return "", nil, false
	}
	for _, tc := range []struct {
		method string
		desc   string
	}{
		{"pair", "(Ljava/lang/Object;)Ljava/lang/Object;"},
		{"arityUnique", "(Ljava/lang/Object;)Ljava/lang/Object;"},
	} {
		wantP, wantR, wantF := types.ResolveInstantiatedSignatureExact(
			sibCtx,
			func(n string) (string, map[string]string, bool) { return invocationSignatureEvidence(sibCtx, n) },
			"demo.Child", recvArgs, tc.method, tc.desc, 1,
		)
		gotP, gotR, gotF := types.ResolveInstantiatedSignatureExactLookup(
			sibCtx,
			invocationMethodSigLookup(sibCtx, tc.method, tc.desc, 1),
			"demo.Child", recvArgs, tc.method, tc.desc, 1,
		)
		if !reflect.DeepEqual(gotP, wantP) || !reflect.DeepEqual(gotR, wantR) || !reflect.DeepEqual(gotF, wantF) {
			t.Fatalf("sibling %s: lookup=(%v,%v,%v) != map=(%v,%v,%v)", tc.method, gotP, gotR, gotF, wantP, wantR, wantF)
		}
	}

	// Tight workbudget fails closed identically.
	tight := makeCtx(2)
	p, r, f := types.ResolveInstantiatedSignatureExactLookup(
		tight,
		invocationMethodSigLookup(tight, "pair", "(Ljava/lang/Object;)Ljava/lang/Object;", 1),
		"demo.Child", recvArgs, "pair", "(Ljava/lang/Object;)Ljava/lang/Object;", 1,
	)
	if len(p) != 0 || r != nil || len(f) != 0 {
		t.Fatalf("expected exhausted workbudget to fail closed, got (%v, %v, %v)", p, r, f)
	}
}
