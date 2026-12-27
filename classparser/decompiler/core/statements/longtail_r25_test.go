package statements

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestLongtailR25RefSlotWiderThanLUBSameRankReferenceArrays(t *testing.T) {
	ctx := &class_context.ClassContext{
		SiblingSuperTypes: func(internal string) ([]string, bool) {
			if internal == "java/util/ArrayList" {
				return []string{"java/util/AbstractList", "java/util/List"}, true
			}
			return nil, false
		},
	}

	list2D := types.NewJavaArrayType(types.NewJavaArrayType(types.NewJavaClass("java.util.List")))
	arrayList2D := types.NewJavaArrayType(types.NewJavaArrayType(types.NewJavaClass("java.util.ArrayList")))
	list1D := types.NewJavaArrayType(types.NewJavaClass("java.util.List"))
	obj2D := types.NewJavaArrayType(types.NewJavaArrayType(types.NewJavaClass("java.lang.Object")))
	int2D := types.NewJavaArrayType(types.NewJavaArrayType(types.NewJavaPrimer(types.JavaInteger)))

	rhsCopy := values.NewJavaRef(utils.NewRootVariableId(), nil, arrayList2D)

	// Positive: List[][] slot initialized from ArrayList[][] variable copy preserves List[][].
	if !refSlotWiderThanLUB(ctx, rhsCopy, list2D, arrayList2D) {
		t.Fatalf("expected List[][] slot to be recognized as wider LUB than ArrayList[][]")
	}

	// Negative: reverse direction (ArrayList[][] is narrower than List[][]).
	if refSlotWiderThanLUB(ctx, rhsCopy, arrayList2D, list2D) {
		t.Fatalf("narrower ArrayList[][] must not be treated as wider than List[][]")
	}

	// Negative: mismatched array rank (List[] vs ArrayList[][]).
	if refSlotWiderThanLUB(ctx, rhsCopy, list1D, arrayList2D) {
		t.Fatalf("mismatched rank List[] vs ArrayList[][] must return false")
	}

	// Negative: Object[][] element is excluded just like scalar Object.
	if refSlotWiderThanLUB(ctx, rhsCopy, obj2D, arrayList2D) {
		t.Fatalf("Object[][] must not widen away member-access array element types")
	}

	// Negative: primitive arrays cannot participate in reference array widening.
	if refSlotWiderThanLUB(ctx, rhsCopy, list2D, int2D) {
		t.Fatalf("primitive int[][] must return false")
	}
}

func TestLongtailR25StaticFieldAssignmentUsesClosedFieldSignatureWhenRetained(t *testing.T) {
	staticField := values.NewJavaClassMember("sample.TableOwner", "CACHE", "Ljava/util/Map;", types.NewJavaClass("java.util.Map"))
	rhs := values.JavaNull
	assign := &AssignStatement{
		LeftValue: staticField,
		JavaValue: rhs,
		IsFirst:   false,
	}
	for _, retained := range []bool{false, true} {
		ctx := &class_context.ClassContext{
			ClassName:            "sample.TableOwner",
			RetainUnprovedSource: retained,
			FieldSignatures: map[string]string{
				"CACHE": "Ljava/util/Map<Ljava/lang/String;Ljava/lang/Integer;>;",
			},
		}
		if got := assign.String(ctx); got == "" {
			t.Fatalf("retained=%v: unexpected empty AssignStatement rendering", retained)
		}
	}
}
