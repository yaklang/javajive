package values

import (
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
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

func TestExpandReceiverReturnTypeFBoundedAndPrecisionInert(t *testing.T) {
	tv := types.NewJavaTypeVariable("T")
	precision := &class_context.ClassContext{
		ClassSig:             "<T::Lpkg/Elem<TT;>;>Ljava/lang/Object;",
		TypeParams:           []string{"T"},
		ClassTypeParams:      []string{"T"},
		RetainUnprovedSource: false,
	}
	if raw, args := expandReceiverReturnType(precision, tv); raw != "pkg.Elem" || len(args) != 1 || args[0].String(precision) != "T" {
		t.Fatalf("precision F-bounded expansion = (%q, %v), want (pkg.Elem, [T])", raw, args)
	}
	malformed := *precision
	malformed.ClassSig = "<T::Lpkg/Elem<TT;>;>INVALID"
	if raw, args := expandReceiverReturnType(&malformed, tv); raw != "" || len(args) != 0 {
		t.Fatalf("malformed signature expanded bare type variable: raw=%q args=%v", raw, args)
	}
	retained := *precision
	retained.RetainUnprovedSource = true
	raw, args := expandReceiverReturnType(&retained, tv)
	if raw != "pkg.Elem" || len(args) != 1 || args[0].String(&retained) != "T" {
		t.Fatalf("retained F-bounded expansion = (%q, %v), want (pkg.Elem, [T])", raw, args)
	}
}

func TestOverloadSlotDiffersAndFailClosed(t *testing.T) {
	completeMeta := func(name string) (callbinding.Class, bool) {
		switch name {
		case "pkg/Util":
			return callbinding.Class{
				Name: "pkg/Util", Parents: []string{"java/lang/Object"},
				MembersComplete: true, ParentsComplete: true,
				Methods: []callbinding.Method{
					{Name: "removeAll", Desc: "(Lpkg/Seq;Ljava/lang/Iterable;)Lpkg/Seq;", Static: true},
					{Name: "removeAll", Desc: "(Lpkg/Seq;Ljava/lang/Object;)Lpkg/Seq;", Static: true},
				},
			}, true
		case "java/lang/Object":
			return callbinding.Class{Name: "java/lang/Object", MembersComplete: true, ParentsComplete: true}, true
		}
		return callbinding.Class{}, false
	}
	ctx := &class_context.ClassContext{InvocationMetadata: completeMeta, RetainUnprovedSource: true}
	call := &FunctionCallExpression{
		ClassName: "pkg.Util", FunctionName: "removeAll",
		Descriptor: "(Lpkg/Seq;Ljava/lang/Iterable;)Lpkg/Seq;", IsStatic: true, Kind: InvokeStatic,
	}
	if call.overloadSlotDiffers(0, ctx) {
		t.Fatal("slot 0 is identical across all same-arity overloads; expected false")
	}
	if !call.overloadSlotDiffers(1, ctx) {
		t.Fatal("slot 1 differs across same-arity overloads; expected true")
	}
	// Incomplete metadata must fail closed (true).
	incomplete := &class_context.ClassContext{
		InvocationMetadata: func(string) (callbinding.Class, bool) { return callbinding.Class{}, false },
		RetainUnprovedSource: true,
	}
	if !call.overloadSlotDiffers(0, incomplete) {
		t.Fatal("incomplete metadata must fail closed to true")
	}
}

func TestRetainedTernaryRawPolyBridgeAndPrecisionInert(t *testing.T) {
	rawArm := NewJavaRef(nil, nil, types.NewJavaClass("java.util.Comparator"))
	rawArm.CustomValue = NewCustomValue(
		func(*class_context.ClassContext) string { return "cmp" },
		func() types.JavaType { return types.NewJavaClass("java.util.Comparator") },
	)
	polyArm := &FunctionCallExpression{
		Object:    NewJavaClassValue(types.NewJavaClass("java.util.Comparator")),
		ClassName: "java.util.Comparator", FunctionName: "naturalOrder",
		Descriptor: "()Ljava/util/Comparator;", IsStatic: true, Kind: InvokeStatic,
		FuncType: &types.JavaFuncType{ReturnType: types.NewJavaClass("java.util.Comparator")},
	}
	precision := &class_context.ClassContext{RetainUnprovedSource: false}
	tern := NewTernaryExpression(NewJavaLiteral(true, types.NewJavaPrimer(types.JavaBoolean)), rawArm, polyArm)
	if s := tern.String(precision); strings.Contains(s, "(java.util.Comparator)(") || strings.Contains(s, "(Comparator)(") {
		t.Fatalf("precision mode mutated ternary arm: %s", s)
	}
	retained := &class_context.ClassContext{RetainUnprovedSource: true}
	if s := tern.String(retained); !strings.Contains(s, "(java.util.Comparator)(java.util.Comparator.naturalOrder())") && !strings.Contains(s, "(Comparator)(") {
		t.Fatalf("retained mode missing raw bridge on bounded poly arm: %s", s)
	}
}

func TestInstanceofNeedsObjectBridgeJLS15202(t *testing.T) {
	meta := func(name string) (callbinding.Class, bool) {
		switch name {
		case "pkg/ClassA":
			return callbinding.Class{Name: "pkg/ClassA", Parents: []string{"java/lang/Object"}, ParentsComplete: true}, true
		case "pkg/ClassB":
			return callbinding.Class{Name: "pkg/ClassB", Parents: []string{"java/lang/Object"}, ParentsComplete: true}, true
		case "pkg/Iface":
			return callbinding.Class{Name: "pkg/Iface", IsInterface: true, ParentsComplete: true}, true
		case "java/lang/Object":
			return callbinding.Class{Name: "java/lang/Object", ParentsComplete: true}, true
		}
		return callbinding.Class{}, false
	}
	op := NewJavaRef(nil, nil, types.NewJavaClass("pkg.ClassA"))
	precision := &class_context.ClassContext{InvocationMetadata: meta, RetainUnprovedSource: false}
	if instanceofNeedsObjectBridge(op, types.NewJavaClass("pkg.ClassB"), precision) {
		t.Fatal("precision mode must not insert Object bridge on instanceof")
	}
	retained := &class_context.ClassContext{InvocationMetadata: meta, RetainUnprovedSource: true}
	if !instanceofNeedsObjectBridge(op, types.NewJavaClass("pkg.ClassB"), retained) {
		t.Fatal("unrelated non-interface classes must require Object bridge in retained mode")
	}
	if instanceofNeedsObjectBridge(op, types.NewJavaClass("pkg.Iface"), retained) {
		t.Fatal("interface target must not require Object bridge")
	}
}
