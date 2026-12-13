package types

import (
	"strings"
	"testing"
	"time"
)

func TestAdversarialSignatureAndArrayDescriptorDepth(t *testing.T) {
	// 1. 16,000-level nested generic signature must fail cleanly without stack overflow.
	deepGen := strings.Repeat("LA<", 16000) + "I" + strings.Repeat(">;", 16000)
	start := time.Now()
	if got := ParseSignature(deepGen); got != nil {
		t.Fatalf("expected nil on 16,000-deep generic signature, got %v", got)
	}
	var refs []string
	if _, ok := scanTypeVarRefs(deepGen, &refs); ok {
		t.Fatalf("expected scanTypeVarRefs failure on 16,000-deep generic signature")
	}

	// 2. 65,000-dimensional array descriptor must fail cleanly without stack overflow.
	deepArr := strings.Repeat("[", 65000) + "I"
	if _, _, err := ParseJavaDescription(deepArr); err == nil {
		t.Fatalf("expected error on 65,000-dim array descriptor")
	}
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
		t.Fatalf("adversarial signature checks took %v", elapsed)
	}
}

func TestCachedClassTypeOversizedNotCached(t *testing.T) {
	longName := strings.Repeat("a/", 200) + "Foo"
	jc := cachedClassType(longName)
	if jc == nil || !strings.HasSuffix(jc.Name, ".Foo") {
		t.Fatalf("unexpected JavaClass: %+v", jc)
	}
	if _, ok := javaClassTypeCache.Load(longName); ok {
		t.Fatalf("oversized class name should not be retained in javaClassTypeCache")
	}
}
