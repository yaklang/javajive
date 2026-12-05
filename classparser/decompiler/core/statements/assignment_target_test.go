package statements

import (
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestSubIntAssignmentContexts(t *testing.T) {
	i := types.NewJavaPrimer(types.JavaInteger)
	lit := func(n int) values.JavaValue { return values.NewJavaLiteral(n, i) }
	ctx := &class_context.ClassContext{}
	n := values.NewJavaRef(utils.NewRootVariableId(), nil, i)
	for _, row := range []struct {
		target string
		lo, hi int
	}{{types.JavaByte, -128, 127}, {types.JavaShort, -32768, 32767}, {types.JavaChar, 0, 65535}} {
		target := types.NewJavaPrimer(row.target)
		ref := values.NewJavaRef(n.Id.Next(), nil, target)
		ref.WebDeclType = target
		for _, rhs := range []struct {
			value values.JavaValue
			cast  bool
		}{
			{lit(row.lo), false}, {lit(row.hi), false}, {lit(row.lo - 1), true}, {lit(row.hi + 1), true},
			{values.NewBinaryExpression(lit(row.hi+1), lit(1), values.SUB, i), false},
			{values.NewTernaryExpression(values.NewJavaLiteral(true, types.NewJavaPrimer(types.JavaBoolean)), lit(row.lo), lit(row.hi+1)), false},
			{values.NewBinaryExpression(n, lit(1), values.SHL, i), true},
			{values.NewBinaryExpression(lit(1), lit(0), values.DIV, i), true},
		} {
			decl := NewAssignStatement(ref, rhs.value, true).String(ctx)
			expr := values.NewAssignmentExpression(ref, rhs.value, -1, nil)
			if !strings.HasPrefix(decl, row.target+" ") || expr.Type().String(ctx) != row.target {
				t.Fatalf("declaration %q, assignment type %v", decl, expr.Type())
			}
			for _, source := range []string{decl, expr.String(ctx), NewAssignStatement(ref, rhs.value, false).String(ctx)} {
				if strings.Contains(source, "("+row.target+")") != rhs.cast {
					t.Errorf("%s: want cast=%v", source, rhs.cast)
				}
			}
		}
	}
}

func TestGenericLocalReturnAndReassignmentTargets(t *testing.T) {
	ctx := &class_context.ClassContext{ClassSig: "<V:Ljava/lang/Object;>Ljava/lang/Object;", TypeParams: []string{"V"},
		SiblingSuperTypes: func(n string) ([]string, bool) {
			if n == "p/Child" {
				return []string{"p/Parent"}, true
			}
			return nil, false
		}}
	id := utils.NewRootVariableId()
	for _, row := range []struct {
		name, target, source string
		bridge               bool
	}{
		{"variable", "TV;", "Ljava/lang/Object;", false},
		{"array", "[Lp/Item<TV;>;", "[Lp/Item<*>;", false},
		{"capture", "Lp/Parent<+Ljava/lang/Number;>;", "Lp/Child<*>;", true},
	} {
		t.Run(row.name, func(t *testing.T) {
			target, actual := types.ParseSignature(row.target), types.ParseSignature(row.source)
			ctx.FunctionType = types.NewJavaFuncType("", nil, target)
			left, right := values.NewJavaRef(id, nil, target), values.NewJavaRef(id.Next(), nil, actual)
			decl := NewAssignStatement(left, right, true).String(ctx)
			if !strings.HasPrefix(decl, target.String(ctx)+" ") {
				t.Fatalf("lost source declaration: %s", decl)
			}
			for _, source := range []string{decl, NewAssignStatement(left, right, false).String(ctx), NewReturnStatement(right).String(ctx)} {
				if !strings.Contains(source, "("+target.String(ctx)+")") || strings.Contains(source, "Parent<?>)") != row.bridge {
					t.Errorf("target %s, got %s", row.target, source)
				}
			}
		})
	}
}
