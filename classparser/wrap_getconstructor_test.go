package javaclassparser

import (
	"os"
	"strings"
	"testing"
)

func TestWrapUncaughtGetConstructorDecompileIsLoadBearing(t *testing.T) {
	// The original constructor already protects getConstructor with NSME and
	// throws CodeGenerationException; disabling a text rewrite must not remove it.
	raw, err := os.ReadFile("testdata/regression/SpringAddDelegateTransformer.class")
	if err != nil {
		t.Fatal(err)
	}
	assertReviewedHandlerMultiplicity(t, raw)
	source, err := Decompile(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !ctorGetConstructorWrapped(source) || !strings.Contains(source, "throw new CodeGenerationException(") {
		t.Fatalf("original constructor handler lost:\n%s", source)
	}
}

func ctorGetConstructorWrapped(src string) bool {
	idx := strings.Index(src, "public AddDelegateTransformer(")
	if idx < 0 {
		return false
	}
	end := strings.Index(src[idx:], "public void begin_class")
	if end < 0 {
		end = len(src) - idx
	}
	ctor := src[idx : idx+end]
	return strings.Contains(ctor, "try{") && strings.Contains(ctor, "getConstructor") &&
		strings.Contains(ctor, "catch(NoSuchMethodException")
}
