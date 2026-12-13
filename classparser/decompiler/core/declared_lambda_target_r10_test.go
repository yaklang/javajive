package core

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
)

func TestInferDeclaredSamRetainedRefusesUnboundParameterizedParamToken(t *testing.T) {
	// Functional interface: interface CtxSupplier<R, T> { T get(Ctx<R> ctx); }
	// With erased instantiatedMethodType (Lexample/Ctx;)Ljava/lang/Void;, T=Void is known
	// while R occurs only inside parameterized parameter token Ctx<R>.
	// Defaulting R to Object would fabricate Ctx<Object> and break invariance.
	got := inferDeclaredSamInstantiationRetained(
		"example.CtxSupplier",
		"<R:Ljava/lang/Object;T:Ljava/lang/Object;>Ljava/lang/Object;",
		"(Lexample/Ctx<TR;>;)TT;",
		"(Lexample/Ctx;)Ljava/lang/Object;",
		"(Lexample/Ctx;)Ljava/lang/Void;",
		nil,
		nil,
	)
	if got != nil {
		t.Fatalf("expected nil for unbound formal inside parameterized SAM param token, got %v", got)
	}

	// Concrete parameterized parameter token with bound return formal still succeeds.
	okGot := inferDeclaredSamInstantiationRetained(
		"example.FixedBoxSupplier",
		"<T:Ljava/lang/Object;>Ljava/lang/Object;",
		"(Lexample/Ctx<Ljava/lang/String;>;)TT;",
		"(Lexample/Ctx;)Ljava/lang/Object;",
		"(Lexample/Ctx;)Ljava/lang/Void;",
		nil,
		nil,
	)
	ctx := &class_context.ClassContext{}
	if okGot == nil || okGot.String(ctx) != "FixedBoxSupplier<Void>" {
		t.Fatalf("expected FixedBoxSupplier<Void> when all class formals are bound, got %v", okGot)
	}
}
