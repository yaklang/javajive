package statements

import (
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestBooleanLocalDeclarationUsesItsConsumerDomain(t *testing.T) {
	for _, target := range []string{types.JavaBoolean, types.JavaInteger} {
		for _, words := range [][2]int{{0, 1}, {2, -1}, {-2, 3}} {
			for _, first := range []bool{false, true} {
				condition := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaPrimer(types.JavaBoolean))
				condition.IsParam = true
				condition.Id.SetName("condition")
				right := values.NewTernaryExpression(condition, values.NewJavaLiteral(words[0], types.NewJavaPrimer(types.JavaInteger)), values.NewJavaLiteral(words[1], types.NewJavaPrimer(types.JavaInteger)))
				left := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaPrimer(target))
				left.Id.SetName("result")
				statement := &AssignStatement{LeftValue: left, JavaValue: right, IsFirst: first}
				got := statement.String(&class_context.ClassContext{})
				prefix := "result = "
				if first {
					prefix = target + " " + prefix
				}
				if !strings.HasPrefix(got, prefix) {
					t.Fatalf("target=%s words=%v first=%v source=%s", target, words, first, got)
				}
				if right.Type().String(nil) != types.JavaInteger || left.Type().String(nil) != target {
					t.Fatal("consumer rendering changed the producer or binding type")
				}
			}
		}
	}
}

func TestObjectToConcreteFieldStoreCastAndTargetViewCoerce(t *testing.T) {
	ctx := &class_context.ClassContext{}
	recv := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("algo.Node"))
	objType := types.NewJavaClass("java.lang.Object")
	nodeType := types.NewJavaClass("algo.Node")
	rhsRef := values.NewJavaRef(utils.NewRootVariableId().Next(), nil, objType)
	rhsRef.Id.SetName("var2")

	// Positive: Object RHS assigned to concrete non-Object field emits cast.
	leftNode := values.NewRefMember(recv, "next", nodeType)
	stmt := NewAssignStatement(leftNode, rhsRef, false)
	got := stmt.String(ctx)
	if !strings.Contains(got, "(Node)") && !strings.Contains(got, "(algo.Node)") {
		t.Fatalf("expected concrete field cast on Object RHS, got: %s", got)
	}

	// Kill-switch ON disables cast.

	// Negatives: Object field or primitive field must not emit cast.
	if cast := objectToConcreteFieldStoreCast(ctx, values.NewRefMember(recv, "obj", objType), rhsRef); cast != "" {
		t.Fatalf("Object target field emitted cast: %q", cast)
	}
	if cast := objectToConcreteFieldStoreCast(ctx, values.NewRefMember(recv, "num", types.NewJavaPrimer(types.JavaInteger)), rhsRef); cast != "" {
		t.Fatalf("primitive target field emitted cast: %q", cast)
	}

	// TargetView coercion: WebDeclType=int overrides StackVar type=boolean for bitwise RHS.
	boolType := types.NewJavaPrimer(types.JavaBoolean)
	intType := types.NewJavaPrimer(types.JavaInteger)
	pBool := values.NewJavaRef(utils.NewRootVariableId().Next(), nil, boolType)
	pBool.IsParam = true
	pBool.Id.SetName("b")
	lhs := values.NewJavaRef(utils.NewRootVariableId().Next(), nil, boolType)
	lhs.WebDeclType = intType
	lhs.Id.SetName("out")
	rhsBool := values.NewBinaryExpression(pBool, pBool, values.AND, boolType)
	coerceStmt := &AssignStatement{LeftValue: lhs, JavaValue: rhsBool}
	coerced := coerceStmt.String(ctx)
	if !strings.Contains(coerced, "? (1) : (0)") {
		t.Fatalf("expected targetView WebDeclType=int to coerce boolean bitwise expression, got: %s", coerced)
	}

}
