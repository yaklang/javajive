package class_context

import "testing"

func TestLongtailR18ClassSigObscuringAndQualifiedStaticField(t *testing.T) {
	sigCases := []struct {
		sig    string
		target string
		want   bool
	}{
		{"<T:Ljava/lang/Object;>Ljava/lang/Object;", "T", true},
		{"<T:Ljava/lang/Object;>Ljava/lang/Object;", "U", false},
		{"<A:Ljava/lang/Number;:Ljava/lang/Comparable<TA;>;B:Ljava/util/List<[Ljava/lang/String;>;>Ljava/lang/Object;", "B", true},
		{"<A:Ljava/lang/Number;:Ljava/lang/Comparable<TA;>;B:Ljava/util/List<[Ljava/lang/String;>;>Ljava/lang/Object;", "Comparable", false},
		{"Ljava/lang/Object;", "Object", false},
		{"", "T", false},
		{"<Bad", "Bad", false},
	}
	for _, tc := range sigCases {
		if got := classSigDeclaresTypeParam(tc.sig, tc.target); got != tc.want {
			t.Fatalf("classSigDeclaresTypeParam(%q, %q) = %v, want %v", tc.sig, tc.target, got, tc.want)
		}
	}

	// Per JLS 6.3, inside a static method of class `p.p<Other>`, `TypeParams`
	// is empty (cannot legally reference `Other`), yet `Other` from `ClassSig`
	// still obscures same-package simple type name `Other`.
	ctx := &ClassContext{
		ClassName:   "p.p",
		PackageName: "p",
		ClassSig:    "<Other:Ljava/lang/Object;>Ljava/lang/Object;",
	}
	if ctx.staticOwnerTypeSyntax("p.Other", "Other") {
		t.Fatal("expected enclosing ClassSig formal Other to obscure simple type name Other in static context")
	}
	if !ctx.staticOwnerTypeSyntax("p.Unrelated", "Unrelated") {
		t.Fatal("expected unobscured simple type name Unrelated to be accepted")
	}

	// StaticFieldSelectionQualified must always qualify own-class static reads
	// (JLS 8.3.3/16.8 forward-reference legality in <clinit>), while normal
	// StaticFieldSelection omits the own-class qualifier.
	ownCtx := &ClassContext{
		ClassName:    "example.Rename",
		PackageName:  "example",
		FunctionName: "<clinit>",
	}
	if got := ownCtx.StaticFieldSelection("example.Rename", "TARGET"); got != "TARGET" {
		t.Fatalf("StaticFieldSelection = %q, want TARGET", got)
	}
	if got := ownCtx.StaticFieldSelectionQualified("example.Rename", "TARGET"); got != "Rename.TARGET" {
		t.Fatalf("StaticFieldSelectionQualified = %q, want Rename.TARGET", got)
	}
}
