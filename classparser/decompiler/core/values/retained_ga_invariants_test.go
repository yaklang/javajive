package values

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

// Every retained-source recovery is gated on RetainUnprovedSource so the
// precision mode keeps rendering each original CHECKCAST and erased formal.
func TestRetainedRecoveriesAreInertInPrecisionMode(t *testing.T) {
	precision := &class_context.ClassContext{
		ClassSig:          "<T:Ljava/lang/Object;>Ljava/lang/Object;",
		CurrentMethodSig:  "(TT;)V",
		CurrentMethodDesc: "(Ljava/lang/Object;)V",
	}
	ref := NewJavaRef(nil, nil, types.NewJavaClass("java.lang.Object"))
	if got := recoverParameterGenericType(precision, ref); got != nil {
		t.Fatalf("precision mode recovered a generic parameter type: %v", got)
	}
	if got := SyntheticBoundErasureTypeVar(precision, ref, types.NewJavaClass("java.lang.Object")); got != nil {
		t.Fatalf("precision mode rewrote a checkcast into a type variable: %v", got)
	}
	call := &FunctionCallExpression{FunctionName: "set", Kind: InvokeVirtual}
	if call.unprovenInheritedFormalUpcast(ref, &types.JavaClass{Name: "a.A"}, &types.JavaClass{Name: "a.B"}, precision) {
		t.Fatal("precision mode suppressed an erased-formal cast")
	}
}

// A type variable's erased first bound is a JVM descriptor head (`Lpkg/Bound;`);
// the bound-erasure recognition compares it against a dotted class name.
func TestTypeVarFirstBoundErasureIsDottedClassName(t *testing.T) {
	ctx := &class_context.ClassContext{
		ClassSig:         "<T::Ljava/lang/Comparable<TT;>;>Ljava/lang/Object;",
		CurrentMethodSig: "<O:Lpkg/Bound;>(Ljava/lang/Class<TO;>;)V",
		TypeParams:       []string{"T", "O"},
	}
	if got := typeVarFirstBoundErasure(ctx, "O"); got != "pkg.Bound" {
		t.Fatalf("method-scope bound erasure = %q, want pkg.Bound", got)
	}
	if got := typeVarFirstBoundErasure(ctx, "T"); got != "java.lang.Comparable" {
		t.Fatalf("class-scope bound erasure = %q, want java.lang.Comparable", got)
	}
	if got := typeVarFirstBoundErasure(ctx, "Unknown"); got != "" {
		t.Fatalf("undeclared variable resolved to %q", got)
	}
}

func TestJDKBoundErasureReturnProducers(t *testing.T) {
	o := types.NewJavaTypeVariable("O")
	if got := jdkBoundErasureReturn("java.lang.Class", "cast", 1, []types.JavaType{o}); got == nil {
		t.Fatal("Class<O>.cast must return O")
	}
	if got := jdkBoundErasureReturn("java.lang.Class", "isInstance", 1, []types.JavaType{o}); got != nil {
		t.Fatalf("Class.isInstance is not a type-argument producer: %v", got)
	}
	if got := jdkBoundErasureReturn("java.util.List", "get", 1, []types.JavaType{o}); got == nil {
		t.Fatal("List<O>.get must return O")
	}
	if got := jdkBoundErasureReturn("java.util.List", "size", 0, []types.JavaType{o}); got != nil {
		t.Fatalf("List.size is not a type-argument producer: %v", got)
	}
	super := &types.JavaWildcardType{Variant: "super", Bound: o}
	if got := jdkBoundErasureReturn("java.util.Optional", "get", 0, []types.JavaType{super}); got != nil {
		t.Fatalf("a lower-bounded wildcard is only Object, got %v", got)
	}
}

// A reference that is not the descriptor-seeded original parameter never
// borrows a parameter's generic Signature type, even in retained mode.
func TestRecoverParameterGenericTypeRequiresOriginalParameter(t *testing.T) {
	retained := &class_context.ClassContext{
		RetainUnprovedSource: true,
		ClassSig:             "<T:Ljava/lang/Object;>Ljava/lang/Object;",
		CurrentMethodSig:     "(TT;)V",
		CurrentMethodDesc:    "(Ljava/lang/Object;)V",
	}
	local := NewJavaRef(nil, nil, types.NewJavaClass("java.lang.Object"))
	if got := recoverParameterGenericType(retained, local); got != nil {
		t.Fatalf("a plain local borrowed a parameter generic type: %v", got)
	}
	if got := recoverParameterGenericType(retained, nil); got != nil {
		t.Fatalf("nil reference recovered a type: %v", got)
	}
}
