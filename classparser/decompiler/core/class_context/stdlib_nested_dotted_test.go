package class_context

import "testing"

func TestExternalNestedNameRequiresDeclarationEvidenceWithoutArchive(t *testing.T) {
	ctx := &ClassContext{PackageName: "example.dependency"}
	const binary = "example.dependency.Outer$Member"
	if got := ctx.ShortTypeName(binary); got != "Outer$Member" {
		t.Fatalf("unresolved binary name = %q", got)
	}
	ctx.DeclarationSourceName = func(name string) (string, bool) {
		return "example.dependency.Outer.Member", name == binary
	}
	if got := ctx.ShortTypeName(binary); got != "example.dependency.Outer.Member" {
		t.Fatalf("resolved same-package member = %q", got)
	}
}
