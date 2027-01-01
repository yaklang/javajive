package types

import "testing"

func TestLongtailR27ShadowedFormalTypeParameterBoundQualified(t *testing.T) {
	// When a formal type parameter is named `Object`, any sibling or self bound
	// referencing `Ljava/lang/Object;` must remain package-qualified (`java.lang.Object`)
	// instead of collapsing to `Object`, which javac would resolve to the type
	// variable `Object` and reject with `cyclic inheritance involving Object`.
	header := ParseClassSignature(
		"<TableModel:Ljava/lang/Object;Object:Ljava/lang/Object;>Ljava/lang/Object;",
		nil,
	)
	const wantHeader = "<TableModel extends java.lang.Object, Object extends java.lang.Object>"
	if header != wantHeader {
		t.Fatalf("ParseClassSignature shadowed Object formal = %q, want %q", header, wantHeader)
	}

	// Ordinary non-shadowed `<T:Ljava/lang/Object;>` keeps unqualified `extends Object`.
	if normalHeader := ParseClassSignature("<T:Ljava/lang/Object;>Ljava/lang/Object;", nil); normalHeader != "<T extends Object>" {
		t.Fatalf("ParseClassSignature non-shadowed formal = %q, want \"<T extends Object>\"", normalHeader)
	}

	// Method-level formal `<Entry:Ldemo/Node;Node:Ljava/lang/Object;>(TNode;)TEntry;`
	// must package-qualify `demo.Node` when a sibling formal is named `Node`.
	methodHeader, _, _ := ParseMethodSignatureFull("<Entry:Ldemo/Node;Node:Ljava/lang/Object;>(TNode;)TEntry;", nil)
	const wantMethodHeader = "<Entry extends demo.Node, Node>"
	if methodHeader != wantMethodHeader {
		t.Fatalf("ParseMethodSignatureFull shadowed Node formal = %q, want %q", methodHeader, wantMethodHeader)
	}
}
