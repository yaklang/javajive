package values

import (
	"context"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	"github.com/yaklang/javajive/internal/workbudget"
)

func TestFunctionCallQualifiesRestrictedYieldIdentifier(t *testing.T) {
	ctx := &class_context.ClassContext{ClassName: "pkg.Worker", PackageName: "pkg", FunctionName: "run"}
	ownerVal := NewJavaClassValue(types.NewJavaClass("pkg.Worker"))

	yieldCall := &FunctionCallExpression{
		Object:       ownerVal,
		ClassName:    "pkg.Worker",
		FunctionName: "yield",
		Descriptor:   "()V",
		IsStatic:     true,
		Kind:         InvokeStatic,
	}
	if got := yieldCall.String(ctx); got != "Worker.yield()" {
		t.Fatalf("same-class static yield() = %q, want %q", got, "Worker.yield()")
	}

	stepCall := &FunctionCallExpression{
		Object:       ownerVal,
		ClassName:    "pkg.Worker",
		FunctionName: "step",
		Descriptor:   "()V",
		IsStatic:     true,
		Kind:         InvokeStatic,
	}
	if got := stepCall.String(ctx); got != "step()" {
		t.Fatalf("same-class static step() = %q, want %q", got, "step()")
	}

	// An empty lexical receiver must also not produce unqualified `yield()`.
	ctx.SourceLexicalInvocationReceiver = func(any) (string, bool) { return "", true }
	if got := yieldCall.String(ctx); got != "Worker.yield()" {
		t.Fatalf("lexical empty-receiver yield() = %q, want %q", got, "Worker.yield()")
	}
	thisRef := NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("pkg.Worker"))
	thisRef.IsThis = true
	instYield := &FunctionCallExpression{
		Object:       thisRef,
		ClassName:    "pkg.Worker",
		FunctionName: "yield",
		Descriptor:   "()V",
		Kind:         InvokeVirtual,
	}
	if got := instYield.String(ctx); got != "this.yield()" {
		t.Fatalf("lexical empty-receiver instance yield() = %q, want %q", got, "this.yield()")
	}
}

func TestLexicalMethodErasureMemoizationMatchesDirect(t *testing.T) {
	ctx := &class_context.ClassContext{ClassName: "pkg.Box", PackageName: "pkg", FunctionName: "map"}
	ownerSig := "<A:Ljava/lang/Number;>Ljava/lang/Object;"
	methodSig := "<B:TA;>(TB;)TA;"

	got1, ok1 := lexicalMethodErasure(ctx, ownerSig, methodSig)
	got2, ok2 := lexicalMethodErasure(ctx, ownerSig, methodSig)
	if !ok1 || !ok2 || got1 != "(Ljava/lang/Number;)Ljava/lang/Number;" || got1 != got2 {
		t.Fatalf("no-scope memo mismatch: (%q,%t) vs (%q,%t)", got1, ok1, got2, ok2)
	}

	// Scoped signatures must key independently and reflect updated lexical scopes.
	ctx.LexicalTypeParamSignatures = []string{"<Outer:Ljava/lang/CharSequence;>Ljava/lang/Object;"}
	scopedSig := "(TOuter;TA;)TA;"
	sg1, sok1 := lexicalMethodErasure(ctx, ownerSig, scopedSig)
	sg2, sok2 := lexicalMethodErasure(ctx, ownerSig, scopedSig)
	if !sok1 || !sok2 || sg1 != "(Ljava/lang/CharSequence;Ljava/lang/Number;)Ljava/lang/Number;" || sg1 != sg2 {
		t.Fatalf("scoped memo mismatch: (%q,%t) vs (%q,%t)", sg1, sok1, sg2, sok2)
	}

	// Changing lexical scopes must not return stale results.
	ctx.LexicalTypeParamSignatures = []string{"<Outer:Ljava/lang/String;>Ljava/lang/Object;"}
	sg3, sok3 := lexicalMethodErasure(ctx, ownerSig, scopedSig)
	if !sok3 || sg3 != "(Ljava/lang/String;Ljava/lang/Number;)Ljava/lang/Number;" {
		t.Fatalf("updated scope returned stale value: (%q,%t)", sg3, sok3)
	}

	// Work-budget exhaustion must still reject even on a cached entry.
	ctx.Work = workbudget.New(context.Background(), workbudget.Limits{MaxGraphScans: 1})
	if _, ok := lexicalMethodErasure(ctx, ownerSig, scopedSig); ok {
		t.Fatal("cached lexicalMethodErasure bypassed work budget")
	}
}
