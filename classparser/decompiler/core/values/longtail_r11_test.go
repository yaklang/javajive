package values

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestNullLiteralSurvivesStringTypeReset(t *testing.T) {
	ctx := &class_context.ClassContext{}

	nullLit := NewJavaLiteral("null", types.NewJavaClass("java.lang.Object"))
	if !IsNullLiteral(nullLit) {
		t.Fatal("expected aconst_null literal to be recognized as null")
	}
	if got := nullLit.String(ctx); got != "null" {
		t.Fatalf("before ResetTypeRef: got %q, want %q", got, "null")
	}

	// Simulate in-place narrowing to java.lang.String (e.g. assigning null to a String local/argument).
	nullLit.Type().ResetTypeRef(types.NewJavaClass("java.lang.String"))
	if !IsNullLiteral(nullLit) {
		t.Fatal("null literal lost null identity after ResetTypeRef(java.lang.String)")
	}
	if got := nullLit.String(ctx); got != "null" {
		t.Fatalf("after ResetTypeRef(java.lang.String): got %q, want %q", got, "null")
	}
	if n := literalExactOutputBytes(nullLit, ctx); n != 4 {
		t.Fatalf("after ResetTypeRef(java.lang.String): exact bytes = %d, want 4", n)
	}

	// Direct JavaType replacement to String must also keep null identity.
	nullLit.JavaType = types.NewJavaClass("java.lang.String")
	if !IsNullLiteral(nullLit) || nullLit.String(ctx) != "null" {
		t.Fatalf("after direct JavaType=String: isNull=%v str=%q", IsNullLiteral(nullLit), nullLit.String(ctx))
	}

	// Mutating Data invalidates the null-literal identity.
	nullLit.Data = "other"
	if IsNullLiteral(nullLit) {
		t.Fatal("mutated Data must invalidate IsNullLiteral")
	}

	// Genuine String literal "null" must remain quoted.
	strLit := NewJavaLiteral("null", types.NewJavaClass("java.lang.String"))
	if IsNullLiteral(strLit) {
		t.Fatal("String literal \"null\" must not be treated as null keyword")
	}
	if got := strLit.String(ctx); got != `"null"` {
		t.Fatalf("String literal \"null\": got %q, want %q", got, `"null"`)
	}
	if n := literalExactOutputBytes(strLit, ctx); n != 6 {
		t.Fatalf("String literal \"null\": exact bytes = %d, want 6", n)
	}
}

func TestRetainMethodReferenceTargetCopiesRawAndTargetTypes(t *testing.T) {
	ctx := &class_context.ClassContext{}
	raw := types.NewJavaClass("java.util.function.Function")
	target := types.NewParameterizedType("java.util.function.Function", []types.JavaType{
		types.NewJavaClass("java.lang.String"),
		types.NewJavaClass("java.lang.Integer"),
	})
	ref := NewUncapturedMethodReferenceSource(MethodReferenceSource{
		Kind:           6,
		Owner:          "java/lang/Integer",
		Member:         "valueOf",
		Descriptor:     "(Ljava/lang/String;)Ljava/lang/Integer;",
		CallName:       "apply",
		CallDescriptor: "()Ljava/util/function/Function;",
		ErasedSAM:      "(Ljava/lang/Object;)Ljava/lang/Object;",
		Instantiated:   "(Ljava/lang/String;)Ljava/lang/Integer;",
	}, raw)
	if ref == nil {
		t.Fatal("expected uncaptured method reference source")
	}
	retained, ok := ref.RetainMethodReferenceTarget(raw, target)
	if !ok || retained == nil {
		t.Fatal("RetainMethodReferenceTarget rejected valid target")
	}
	// Mutating the caller's raw type object must not corrupt the retained cast.
	raw.ResetTypeRef(types.NewJavaClass("java.lang.Object"))
	got := retained.String(ctx)
	if got != "(Function) ((Function<String, Integer>) (Integer::valueOf))" &&
		got != "(java.util.function.Function) ((java.util.function.Function<java.lang.String, java.lang.Integer>) (java.lang.Integer::valueOf))" {
		t.Fatalf("unexpected retained method reference rendering: %s", got)
	}
}

func TestPlanErasedFactoryReceiverOneArgWrappingZeroArg(t *testing.T) {
	f, ctx, classes := erasedFactoryReceiverFixture()
	factory := classes["proof/Factory"]
	factory.Methods = append(factory.Methods, callbinding.Method{
		Name:            "wrap",
		Desc:            "(Lproof/Cell;)Lproof/Cell;",
		Signature:       "<T:Ljava/lang/Object;>(Lproof/Cell<-TT;>;)Lproof/Cell<TT;>;",
		Generic:         true,
		Static:          true,
		Public:          true,
		ExceptionsKnown: true,
	})
	classes[factory.Name] = factory

	inner := f.Object.(*FunctionCallExpression)
	wrapFT, err := types.ParseMethodDescriptor("(Lproof/Cell;)Lproof/Cell;")
	if err != nil {
		t.Fatal(err)
	}
	outer := &FunctionCallExpression{
		ClassName:    "proof.Factory",
		FunctionName: "wrap",
		Descriptor:   "(Lproof/Cell;)Lproof/Cell;",
		FuncType:     wrapFT.FunctionType(),
		IsStatic:     true,
		Kind:         InvokeStatic,
		HasOriginPC:  true,
		OriginPC:     10,
		Arguments:    []JavaValue{inner},
	}
	f.Object = outer

	planned, ok := f.planErasedFactoryReceiver(ctx)
	if !ok || planned == nil {
		t.Fatal("expected 1-arg static generic factory wrapping 0-arg static generic factory to plan")
	}

	// Non-factory argument must still be rejected.
	outer.Arguments = []JavaValue{NewJavaLiteral("null", types.NewJavaClass("proof.Cell"))}
	if bad, ok := f.planErasedFactoryReceiver(ctx); ok || bad != nil {
		t.Fatal("1-arg factory with non-factory argument must not plan")
	}
}
