package rewriter

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	coreutils "github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestLongtailR31ArrayCompoundFoldAndTempIndexInline(t *testing.T) {
	makeCharXorPair := func() ([]statements.Statement, []*values.JavaRef, *coreutils.VariableId) {
		arrID := &coreutils.VariableId{Name: "var0"}
		offID := &coreutils.VariableId{Name: "var1"}
		maskID := &coreutils.VariableId{Name: "var3"}
		tmpID := &coreutils.VariableId{Name: "var4"}

		charArrType := types.NewJavaArrayType(types.NewJavaPrimer(types.JavaChar))
		intType := types.NewJavaPrimer(types.JavaInteger)

		arrParam := values.NewJavaRef(arrID, nil, charArrType)
		arrParam.IsParam = true
		offParam := values.NewJavaRef(offID, nil, intType)
		offParam.IsParam = true
		maskParam := values.NewJavaRef(maskID, nil, intType)
		maskParam.IsParam = true

		tmpDecl := values.NewJavaRef(tmpID, nil, intType)
		idxExpr := values.NewBinaryExpression(
			values.NewJavaRef(offID, nil, intType),
			values.NewJavaLiteral(16, intType),
			values.ADD,
			intType,
		)
		stmt1 := statements.NewAssignStatement(tmpDecl, idxExpr, true)

		loadMem := &values.JavaArrayMember{
			Object: values.NewJavaRef(arrID, nil, charArrType),
			Index:  values.NewJavaRef(tmpID, nil, intType),
		}
		xorExpr := values.NewBinaryExpression(loadMem, values.NewJavaRef(maskID, nil, intType), values.XOR, intType)
		narrow := values.NewOriginalPrimitiveConversion(xorExpr, types.NewJavaPrimer(types.JavaChar), 12)
		storeMem := &values.JavaArrayMember{
			Object: values.NewJavaRef(arrID, nil, charArrType),
			Index:  values.NewJavaRef(tmpID, nil, intType),
		}
		stmt2 := &statements.AssignStatement{
			ArrayMember: storeMem,
			JavaValue:   narrow,
		}
		return []statements.Statement{stmt1, stmt2}, []*values.JavaRef{arrParam, offParam, maskParam}, tmpID
	}

	t.Run("folds_char_array_compound_and_inlines_single_use_pure_index_temp", func(t *testing.T) {
		sts, params, _ := makeCharXorPair()
		ctx := &class_context.ClassContext{RetainUnprovedSource: true}
		RewriteVar(&sts, 4, params, ctx)
		if len(sts) != 1 {
			t.Fatalf("expected temp index folded into 1 statement, got %d", len(sts))
		}
		got := sts[0].String(ctx)
		want := "var0[(var1) + (16)] ^= var3"
		if got != want {
			t.Fatalf("folded statement = %q, want %q", got, want)
		}
	})

	t.Run("strict_mode_without_RetainUnprovedSource_does_not_fold", func(t *testing.T) {
		sts, params, _ := makeCharXorPair()
		ctx := &class_context.ClassContext{RetainUnprovedSource: false}
		RewriteVar(&sts, 4, params, ctx)
		if len(sts) != 2 {
			t.Fatalf("strict mode must preserve 2 statements, got %d", len(sts))
		}
		if as, ok := sts[1].(*statements.AssignStatement); !ok || as.CompoundOp != "" {
			t.Fatalf("strict mode must not set CompoundOp")
		}
	})

	t.Run("multi_use_temp_keeps_declaration_but_folds_compound_assign", func(t *testing.T) {
		sts, params, tmpID := makeCharXorPair()
		sts = append(sts, &statements.ReturnStatement{
			JavaValue: values.NewJavaRef(tmpID, nil, types.NewJavaPrimer(types.JavaInteger)),
		})
		ctx := &class_context.ClassContext{RetainUnprovedSource: true}
		RewriteVar(&sts, 4, params, ctx)
		if len(sts) != 3 {
			t.Fatalf("multi-use temp must not be dropped, got %d statements", len(sts))
		}
		if got := sts[1].String(ctx); got != "var0[var4] ^= var3" {
			t.Fatalf("expected compound assign keeping var4, got %q", got)
		}
	})

	t.Run("throwing_div_index_temp_not_inlined", func(t *testing.T) {
		sts, params, _ := makeCharXorPair()
		// Replace pure (var1 + 16) with throwing (var1 / var3).
		s0 := sts[0].(*statements.AssignStatement)
		s0.JavaValue = values.NewBinaryExpression(
			values.NewJavaRef(params[1].Id, nil, types.NewJavaPrimer(types.JavaInteger)),
			values.NewJavaRef(params[2].Id, nil, types.NewJavaPrimer(types.JavaInteger)),
			values.DIV,
			types.NewJavaPrimer(types.JavaInteger),
		)
		ctx := &class_context.ClassContext{RetainUnprovedSource: true}
		RewriteVar(&sts, 4, params, ctx)
		if len(sts) != 2 {
			t.Fatalf("potentially throwing div index must not be inlined, got %d statements", len(sts))
		}
		if got := sts[1].String(ctx); got != "var0[var4] ^= var3" {
			t.Fatalf("compound assign should still fold safely, got %q", got)
		}
	})
}
