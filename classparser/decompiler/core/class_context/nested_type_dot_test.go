package class_context

import "testing"

// The archive lookup preserves the emitted name. Known dependency declarations
// use their source member names even when hierarchy metadata also resolves them.
func TestNestedTypeShouldDotPrefersArchiveSiblingLookup(t *testing.T) {
	f := &ClassContext{PackageName: "example.caller"}
	f.SiblingSuperTypes = func(name string) ([]string, bool) {
		return nil, name == "example/annotation/OptIn"
	}
	f.SiblingClassAccessible = func(name string) (bool, bool) {
		return true, name == "example/annotation/OptIn"
	}
	if f.nestedTypeShouldDot("example.annotation", "OptIn$Level") {
		t.Fatal("archive sibling was dotted instead of using its flat source unit")
	}
	if !f.nestedTypeShouldDot("java.util", "Map$Entry") {
		t.Fatal("external stdlib nested type was flattened")
	}

	f.SiblingClassAccessible = nil
	f.DeclarationSourceName = func(name string) (string, bool) {
		return "example.annotation.OptIn.Level", name == "example.annotation.OptIn$Level"
	}
	if !f.nestedTypeShouldDot("example.annotation", "OptIn$Level") {
		t.Fatal("known external member was flattened without an archive callback")
	}
	if !f.nestedTypeShouldDot("java.util", "Map$Entry") {
		t.Fatal("external stdlib nested type was flattened without an archive callback")
	}

	// A non-stdlib external type may still use the legacy resolver fallback.
	f.SiblingSuperTypes = func(name string) ([]string, bool) {
		return nil, name == "example/Outer"
	}
	if f.nestedTypeShouldDot("example", "Outer$Inner") {
		t.Fatal("resolved third-party sibling was dotted without an archive callback")
	}
}

func TestNestedTypeShouldDotArchiveFlatSiblingWithoutOuter(t *testing.T) {
	// R8 can shrink or inline the outer class while leaving the flat $ sibling
	// in the archive. Lookup of the full binary name must win over the missing outer.
	f := &ClassContext{PackageName: "com.example.caller"}
	f.SiblingClassAccessible = func(name string) (bool, bool) {
		switch name {
		case "androidx/emoji2/text/EmojiProcessor$Callback":
			return true, true
		case "androidx/emoji2/text/EmojiProcessor":
			return false, true
		default:
			return false, false
		}
	}
	if f.nestedTypeShouldDot("androidx.emoji2.text", "EmojiProcessor$Callback") {
		t.Fatal("archive flat sibling with shrunk outer was dotted into nonexistent Outer.Inner")
	}
}

func TestR8HorizontalMergedDollarOneImportedWhenAccessible(t *testing.T) {
	f := &ClassContext{PackageName: "com.example.caller"}
	f.SiblingClassAccessible = func(name string) (bool, bool) {
		return name == "androidx/cardview/widget/CardView$1", true
	}

	got := f.ShortTypeName("androidx.cardview.widget.CardView$1")
	if got != "CardView$1" {
		t.Fatalf("ShortTypeName(accessible CardView$1) = %q, want CardView$1", got)
	}
	_ = f.ShortTypeName("com.other.Anon$1")

	imports := f.GetAllImported()
	if len(imports) != 1 || imports[0] != "androidx.cardview.widget.CardView$1" {
		t.Fatalf("GetAllImported() = %#v, want [androidx.cardview.widget.CardView$1]", imports)
	}
}
