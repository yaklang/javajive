package values

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

// TestWildcardBoundedMethodFormalRawCast verifies that passing an unbounded or
// bound-incompatible wildcard Class<?> / Class<? super ...> / Class<? extends U>
// to a generic method with a bounded type parameter such as
// `<T extends Enum<T>> T getEnum(Class<T>, String)` emits a raw `(Class)` cast,
// while unbounded `<T>` and bound-compatible `Class<? extends MyEnum>` do not.
func TestWildcardBoundedMethodFormalRawCast(t *testing.T) {
	ctx := &class_context.ClassContext{
		SiblingSuperTypes: func(name string) ([]string, bool) {
			switch name {
			case "pkg/MyEnum":
				return []string{"java/lang/Enum"}, true
			case "pkg/Plain":
				return []string{"java/lang/Object"}, true
			default:
				return nil, false
			}
		},
	}

	boundedSig := "<T:Ljava/lang/Enum<TT;>;>(Ljava/lang/Class<TT;>;Ljava/lang/String;)TT;"
	unboundedSig := "<T:Ljava/lang/Object;>(Ljava/lang/Class<TT;>;)TT;"

	target, ok := types.AsParameterizedType(types.ParseSignature("Ljava/lang/Class<TT;>;"))
	if !ok {
		t.Fatal("failed to parse Class<T>")
	}
	unboundedWild, ok := types.AsParameterizedType(types.ParseSignature("Ljava/lang/Class<*>;"))
	if !ok {
		t.Fatal("failed to parse Class<?>")
	}
	superWild, ok := types.AsParameterizedType(types.ParseSignature("Ljava/lang/Class<-Lpkg/MyEnum;>;"))
	if !ok {
		t.Fatal("failed to parse Class<? super pkg.MyEnum>")
	}
	compatWild, ok := types.AsParameterizedType(types.ParseSignature("Ljava/lang/Class<+Lpkg/MyEnum;>;"))
	if !ok {
		t.Fatal("failed to parse Class<? extends pkg.MyEnum>")
	}
	incompatWild, ok := types.AsParameterizedType(types.ParseSignature("Ljava/lang/Class<+Lpkg/Plain;>;"))
	if !ok {
		t.Fatal("failed to parse Class<? extends pkg.Plain>")
	}

	if got := wildcardBoundedMethodFormalRawCast(ctx, boundedSig, []string{"T"}, "java.lang.Class", target, unboundedWild); got != "Class" {
		t.Fatalf("Class<?> -> <T extends Enum<T>>: got %q, want %q", got, "Class")
	}
	if got := wildcardBoundedMethodFormalRawCast(ctx, boundedSig, []string{"T"}, "java.lang.Class", target, superWild); got != "Class" {
		t.Fatalf("Class<? super MyEnum> -> <T extends Enum<T>>: got %q, want %q", got, "Class")
	}
	if got := wildcardBoundedMethodFormalRawCast(ctx, boundedSig, []string{"T"}, "java.lang.Class", target, incompatWild); got != "Class" {
		t.Fatalf("Class<? extends Plain> -> <T extends Enum<T>>: got %q, want %q", got, "Class")
	}
	if got := wildcardBoundedMethodFormalRawCast(ctx, boundedSig, []string{"T"}, "java.lang.Class", target, compatWild); got != "" {
		t.Fatalf("Class<? extends MyEnum> -> <T extends Enum<T>>: got %q, want empty", got)
	}
	if got := wildcardBoundedMethodFormalRawCast(ctx, unboundedSig, []string{"T"}, "java.lang.Class", target, unboundedWild); got != "" {
		t.Fatalf("Class<?> -> <T>: got %q, want empty", got)
	}
}
