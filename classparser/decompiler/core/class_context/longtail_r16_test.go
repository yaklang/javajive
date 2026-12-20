package class_context

import (
	"slices"
	"testing"
)

func TestDottedExternalNestedImportCollisionAndPackagePrivateImportGuard(t *testing.T) {
	t.Run("external_dotted_nested_type_collision_with_same_pkg_outer", func(t *testing.T) {
		ctx := &ClassContext{
			PackageName: "example.model",
			ClassName:   "example.model.Codec",
			SamePkgFQNames: map[string]bool{
				"example.model.Map": true,
			},
			SiblingClassAccessible: func(internal string) (bool, bool) {
				if internal == "example/model/Map" {
					return true, true
				}
				return false, false
			},
		}
		if pkg, simple := ctx.ImportedSimpleName("java.util.Map$Entry"); pkg != "java.util" || simple != "Map" {
			t.Fatalf("ImportedSimpleName(java.util.Map$Entry) = (%q, %q), want (java.util, Map)", pkg, simple)
		}
		// Importing same-package Map first, then java.util.Map$Entry must not
		// emit a conflicting `import java.util.Map;` and must keep Map.Entry qualified.
		ctx.Import("example.model.Map")
		ctx.Import("java.util.Map$Entry")
		if slices.Contains(ctx.GetAllImported(), "java.util.Map") {
			t.Fatalf("conflicting import java.util.Map emitted: %v", ctx.GetAllImported())
		}
		if got := ctx.ShortTypeName("java.util.Map$Entry"); got != "java.util.Map.Entry" {
			t.Fatalf("ShortTypeName(java.util.Map$Entry) = %q, want java.util.Map.Entry", got)
		}
	})

	t.Run("foreign_inaccessible_package_private_class_blocked_from_imports", func(t *testing.T) {
		ctx := &ClassContext{
			PackageName: "example.codec",
			ClassName:   "example.codec.Encoder",
			SiblingClassAccessible: func(internal string) (bool, bool) {
				switch internal {
				case "example/model/HiddenItem":
					return false, true
				case "example/model/PublicItem":
					return true, true
				case "example/codec/LocalHidden":
					return false, true
				default:
					return false, false
				}
			},
		}
		ctx.Import("example.model.HiddenItem")
		ctx.Import("example.model.PublicItem")
		ctx.Import("example.codec.LocalHidden")
		imports := ctx.GetAllImported()
		if slices.Contains(imports, "example.model.HiddenItem") {
			t.Fatalf("inaccessible foreign package-private type leaked into imports: %v", imports)
		}
		if !slices.Contains(imports, "example.model.PublicItem") {
			t.Fatalf("accessible foreign public type missing from imports: %v", imports)
		}
	})
}
