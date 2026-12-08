package class_context

import (
	"slices"
	"testing"
)

func TestBinaryNestedNameRejectsJavaKeywords(t *testing.T) {
	cases := []struct {
		in      string
		wantSrc string
		wantOK  bool
	}{
		{"Outer$Inner", "Outer.Inner", true},
		{"Outer$Mid$Leaf", "Outer.Mid.Leaf", true},
		{"package$DurationInt", "package$DurationInt", false},
		{"Outer$default", "Outer$default", false},
		{"Outer$_", "Outer$_", false},
		{"Outer$class$Inner", "Outer$class$Inner", false},
		{"Outer$1Local", "Outer$1Local", false},
		{"Outer$$Inner", "Outer$$Inner", false},
		{"$Leading", "$Leading", false},
		{"Plain", "Plain", false},
	}
	for _, tc := range cases {
		gotSrc, gotOK := binaryNestedNameToSource(tc.in)
		if gotSrc != tc.wantSrc || gotOK != tc.wantOK {
			t.Fatalf("binaryNestedNameToSource(%q) = (%q, %v), want (%q, %v)", tc.in, gotSrc, gotOK, tc.wantSrc, tc.wantOK)
		}
	}

	f := &ClassContext{
		PackageName: "example.caller",
		SiblingClassAccessible: func(string) (bool, bool) {
			return false, false
		},
	}
	if got := f.ShortTypeName("example.duration.package$DurationInt"); got != "package$DurationInt" {
		t.Fatalf("ShortTypeName(keyword outer) = %q, want package$DurationInt", got)
	}
	if got := f.ShortTypeName("example.api.Outer$default"); got != "Outer$default" {
		t.Fatalf("ShortTypeName(keyword inner) = %q, want Outer$default", got)
	}
	if got := f.ShortTypeName("java.util.Map$Entry"); got != "Map.Entry" {
		t.Fatalf("ShortTypeName(Map$Entry) = %q, want Map.Entry", got)
	}

	wantImports := []string{
		"example.api.Outer$default",
		"example.duration.package$DurationInt",
		"java.util.Map",
	}
	if got := f.GetAllImported(); !slices.Equal(got, wantImports) {
		t.Fatalf("GetAllImported() = %#v, want %#v", got, wantImports)
	}
}
