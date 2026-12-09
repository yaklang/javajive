package values

import (
	"context"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/internal/workbudget"
)

// TestInvocationMethodSignatureEvidenceMatchesMapPath ensures the zero-map
// single-method lookup matches invocationSignatureEvidence on sibling hits,
// InvocationMetadata hits (including empty-signature declarations and last-entry
// precedence), missing methods, and work-budget exhaustion.
func TestInvocationMethodSignatureEvidenceMatchesMapPath(t *testing.T) {
	meta := callbinding.Class{
		Name:            "example/Box",
		Signature:       "<T:Ljava/lang/Object;>Ljava/lang/Object;",
		MembersComplete: true,
		ParentsComplete: true,
		Methods: []callbinding.Method{
			{Name: "get", Desc: "()Ljava/lang/Object;", Signature: "()Told;"},
			{Name: "get", Desc: "()Ljava/lang/Object;", Signature: "()TT;"},
			{Name: "size", Desc: "()I", Signature: ""},
		},
	}

	ctx := &class_context.ClassContext{
		InvocationMetadata: func(name string) (callbinding.Class, bool) {
			if name == meta.Name {
				return meta, true
			}
			return callbinding.Class{}, false
		},
	}

	for _, tc := range []struct {
		name     string
		desc     string
		wantSig  string
		wantDecl bool
	}{
		{"get", "()Ljava/lang/Object;", "()TT;", true},
		{"size", "()I", "", true},
		{"absent", "()V", "", false},
	} {
		wantOwner, wantMap, wantKnown := invocationSignatureEvidence(ctx, meta.Name)
		gotOwner, gotSig, gotDecl, gotKnown := invocationMethodSignatureEvidence(ctx, meta.Name, tc.name, tc.desc)
		mapSig, mapDecl := wantMap[class_context.MethodDescKey(tc.name, tc.desc)]
		if gotKnown != wantKnown || gotOwner != wantOwner || gotDecl != mapDecl || gotSig != mapSig || gotDecl != tc.wantDecl || gotSig != tc.wantSig {
			t.Fatalf("%s%s: got (%q,%q,%v,%v), want (%q,%q,%v,%v)",
				tc.name, tc.desc, gotOwner, gotSig, gotDecl, gotKnown, wantOwner, tc.wantSig, tc.wantDecl, wantKnown)
		}
	}

	// SiblingClassSig takes precedence over InvocationMetadata.
	ctx.SiblingClassSig = func(name string) (string, map[string]string, bool) {
		if name == meta.Name {
			return "<S:Ljava/lang/Object;>Ljava/lang/Object;", map[string]string{
				class_context.MethodDescKey("get", "()Ljava/lang/Object;"): "()TS;",
			}, true
		}
		return "", nil, false
	}
	cs, sig, decl, known := invocationMethodSignatureEvidence(ctx, meta.Name, "get", "()Ljava/lang/Object;")
	if !known || !decl || cs != "<S:Ljava/lang/Object;>Ljava/lang/Object;" || sig != "()TS;" {
		t.Fatalf("sibling hit = (%q,%q,%v,%v), want sibling override", cs, sig, decl, known)
	}

	// Exhausted work budget fails closed identically to invocationSignatureEvidence.
	budgetCtx := &class_context.ClassContext{
		InvocationMetadata: ctx.InvocationMetadata,
		Work:               workbudget.New(context.Background(), workbudget.Limits{MaxGraphEdges: 2}),
	}
	if _, _, _, ok := invocationMethodSignatureEvidence(budgetCtx, meta.Name, "get", "()Ljava/lang/Object;"); ok {
		t.Fatalf("expected budget exhaustion to fail closed")
	}
}
