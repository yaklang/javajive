package types

import "testing"

func TestReflectDiamondAncestorsSubtypeAndCommonSuper(t *testing.T) {
	for _, cls := range []string{
		"java.lang.reflect.Method",
		"java.lang.reflect.Field",
		"java.lang.reflect.Constructor",
		"java.lang.reflect.AccessibleObject",
	} {
		if !HasKnownDirectSupertypes(cls, nil) {
			t.Fatalf("HasKnownDirectSupertypes(%q, nil) = false, want true", cls)
		}
	}
	for _, sub := range []string{
		"java.lang.reflect.Method",
		"java.lang.reflect.Field",
		"java.lang.reflect.Constructor",
	} {
		if !IsReferenceSubtypeBridged(sub, "java.lang.reflect.AccessibleObject", nil) {
			t.Fatalf("expected %s <: java.lang.reflect.AccessibleObject", sub)
		}
		if !IsReferenceSubtypeBridged(sub, "java.lang.reflect.AnnotatedElement", nil) {
			t.Fatalf("expected %s <: java.lang.reflect.AnnotatedElement", sub)
		}
	}
	if !IsReferenceSubtypeBridged("java.lang.reflect.AccessibleObject", "java.lang.reflect.AnnotatedElement", nil) {
		t.Fatal("expected AccessibleObject <: AnnotatedElement")
	}
	if IsReferenceSubtypeBridged("java.lang.reflect.Member", "java.lang.reflect.AccessibleObject", nil) {
		t.Fatal("Member must not be a subtype of AccessibleObject")
	}
	// Unconstrained LUB of Method and Field must remain Member for ternary preservation.
	lub := CommonSuperType(NewJavaClass("java.lang.reflect.Method"), NewJavaClass("java.lang.reflect.Field"))
	if name, ok := RawClassFQN(lub); !ok || name != "java.lang.reflect.Member" {
		t.Fatalf("CommonSuperType(Method, Field) = %v, want java.lang.reflect.Member", lub)
	}
}
