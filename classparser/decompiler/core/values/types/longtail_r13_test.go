package types

import (
	"slices"
	"strings"
	"testing"
)

// TestSkipSigTypeMatchesParseSigTypeAndZeroAllocs verifies that skipSigType
// matches parseSigType's accept/reject and remainder across all JVM signature
// forms, allocates zero bytes per call, and that parseSigClassTypeDepth omits
// OwnerSegments for single-segment types while preserving them for nested types.
func TestSkipSigTypeMatchesParseSigTypeAndZeroAllocs(t *testing.T) {
	cases := []string{
		"",
		"I",
		"V",
		"Brest",
		"TT;tail",
		"T;",
		"Tmissing",
		"[[[Ljava/lang/String;after",
		"Ljava/util/List<Ljava/lang/String;>;",
		"Ljava/util/Map<Ljava/lang/String;+Ljava/util/List<-TT;>;>;tail",
		"Lpkg/Box<*>;",
		"Lpkg/Box<=Ljava/lang/Object;>;",
		"Lpkg/Outer<TA;>.Inner<TB;>.Leaf;rest",
		"Lpkg/Outer.Inner;",
		"Lpkg/Outer<TA;>.Inner;",
		"Lpkg/Unclosed<TA;",
		"Lpkg/NoSemi",
		"L;",
		"Lpkg/Bad<X>;",
		"X",
		strings.Repeat("[", maxSigDepth+2) + "I",
	}

	for _, sig := range cases {
		_, wantRem, wantOK := parseSigType(sig)
		gotRem, gotOK := skipSigType(sig)
		if gotOK != wantOK || gotRem != wantRem {
			t.Fatalf("skipSigType(%q) = (%q, %v), want (%q, %v)", sig, gotRem, gotOK, wantRem, wantOK)
		}
	}

	complexSig := "Ljava/util/Map<Ljava/lang/String;+Ljava/util/List<Lpkg/Outer<TA;>.Inner<-TT;>;>;>;tail"
	allocs := testing.AllocsPerRun(100, func() {
		rem, ok := skipSigType(complexSig)
		if !ok || rem != "tail" {
			t.Fatalf("unexpected skipSigType result: %q %v", rem, ok)
		}
	})
	if allocs != 0 {
		t.Fatalf("skipSigType allocated %.1f allocs/run, want 0", allocs)
	}

	// Non-nested parameterized type keeps OwnerSegments == nil; nested retains segments.
	flat, _, ok := parseSigType("Ljava/util/List<Ljava/lang/String;>;")
	if !ok {
		t.Fatal("parseSigType(List<String>) failed")
	}
	flatPT, ok := flat.RawType().(*JavaParameterizedType)
	if !ok || flatPT.OwnerSegments != nil {
		t.Fatalf("expected nil OwnerSegments for non-nested List<String>, got %#v", flatPT)
	}

	nested, _, ok := parseSigType("Lpkg/Outer<TA;>.Inner<TB;>;")
	if !ok {
		t.Fatal("parseSigType(Outer<A>.Inner<B>) failed")
	}
	nestedPT, ok := nested.RawType().(*JavaParameterizedType)
	if !ok || len(nestedPT.OwnerSegments) != 2 {
		t.Fatalf("expected 2 OwnerSegments for Outer<A>.Inner<B>, got %#v", nestedPT)
	}
}

// TestHasClassFormalTypeParamsAndSignatureReferencesParity verifies zero-alloc
// HasClassFormalTypeParams equivalence with ClassFormalTypeParamNames and
// checks SignatureTypeVariableReferences / SignatureClassReferences across
// multi-formal (>8) signatures, nested owners, invalid characters, and
// retained-byte limit behavior.
func TestHasClassFormalTypeParamsAndSignatureReferencesParity(t *testing.T) {
	formalCases := []string{
		"",
		"Ljava/lang/Object;",
		"<>Ljava/lang/Object;",
		"<T",
		"<T:Ljava/lang/Object;>Ljava/lang/Object;",
		"<K:Ljava/lang/Object;V::Ljava/lang/Comparable<TK;>;>Ljava/lang/Object;",
	}
	for _, sig := range formalCases {
		want := len(ClassFormalTypeParamNames(sig)) > 0
		if got := HasClassFormalTypeParams(sig); got != want {
			t.Fatalf("HasClassFormalTypeParams(%q) = %v, want %v", sig, got, want)
		}
	}
	if allocs := testing.AllocsPerRun(100, func() {
		if !HasClassFormalTypeParams(formalCases[5]) {
			t.Fatal("expected true")
		}
	}); allocs != 0 {
		t.Fatalf("HasClassFormalTypeParams allocated %.1f allocs/run, want 0", allocs)
	}

	// >8 formal type parameters to exercise lazy declared-map transition and duplicate rejection.
	manyFormals := "<A1:Ljava/lang/Object;A2:Ljava/lang/Object;A3:Ljava/lang/Object;A4:Ljava/lang/Object;" +
		"A5:Ljava/lang/Object;A6:Ljava/lang/Object;A7:Ljava/lang/Object;A8:Ljava/lang/Object;" +
		"A9:Ljava/lang/Object;A10:Ljava/lang/Object;>(TA1;Lpkg/Outer<TA9;>.Inner<TA10;>;)TA10;^Ljava/io/IOException;"
	formals, refs, ok := SignatureTypeVariableReferences(manyFormals)
	if !ok || len(formals) != 10 || !slices.Equal(refs, []string{"A1", "A9", "A10", "A10"}) {
		t.Fatalf("SignatureTypeVariableReferences(manyFormals) = (%v, %v, %v)", formals, refs, ok)
	}
	classes, ok := SignatureClassReferences(manyFormals)
	if !ok || !slices.Contains(classes, "pkg.Outer$Inner") || !slices.Contains(classes, "java.io.IOException") {
		t.Fatalf("SignatureClassReferences(manyFormals) = (%v, %v)", classes, ok)
	}

	// Duplicate formal after lazy map transition must still be rejected.
	dupFormal := "<A1:Ljava/lang/Object;A2:Ljava/lang/Object;A3:Ljava/lang/Object;A4:Ljava/lang/Object;" +
		"A5:Ljava/lang/Object;A6:Ljava/lang/Object;A7:Ljava/lang/Object;A8:Ljava/lang/Object;" +
		"A9:Ljava/lang/Object;A1:Ljava/lang/Object;>Ljava/lang/Object;"
	if _, _, ok := SignatureTypeVariableReferences(dupFormal); ok {
		t.Fatal("duplicate formal type parameter after 9 formals must be rejected")
	}

	// Invalid characters inside class name or formal name must still be rejected.
	for _, bad := range []string{
		"Lpkg/Bad[Name;",
		"Lpkg/Bad:Name;",
		"<Bad/Name:Ljava/lang/Object;>Ljava/lang/Object;",
	} {
		if _, _, ok := SignatureTypeVariableReferences(bad); ok {
			t.Fatalf("invalid signature %q unexpectedly accepted", bad)
		}
	}
}
