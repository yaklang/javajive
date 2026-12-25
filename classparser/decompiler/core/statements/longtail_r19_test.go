package statements

import (
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestLongtailR19RawTargetFunctionalTernaryBridgesArms(t *testing.T) {
	fnType := types.NewParameterizedType("java.util.function.Function", []types.JavaType{
		types.NewJavaClass("java.lang.String"),
		types.NewJavaClass("java.lang.Integer"),
	})
	mkLambda := func(expr string) *values.CustomValue {
		cv := values.NewCustomValue(func(*class_context.ClassContext) string { return expr }, func() types.JavaType { return fnType })
		cv.Flag = "lambda"
		return cv
	}
	cond := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaPrimer(types.JavaBoolean))
	cond.Id.SetName("flag")
	ternary := values.NewTernaryExpression(cond, mkLambda("String::length"), mkLambda("String::hashCode"))

	rawTarget := types.NewJavaClass("java.util.function.Function")
	ctxRetain := &class_context.ClassContext{ClassName: "demo.Caller", RetainUnprovedSource: true}

	// Raw functional target in RetainUnprovedSource must cast each parameterized arm.
	bridged := rawTargetFunctionalTernary(ctxRetain, rawTarget, ternary)
	if bridged == ternary {
		t.Fatal("expected rawTargetFunctionalTernary to wrap functional ternary arms for raw target")
	}
	rendered := bridged.String(ctxRetain)
	if !strings.Contains(rendered, "Function<") {
		t.Fatalf("expected instantiated Function<...> arm cast in %q", rendered)
	}

	// Parameterized target must NOT be rewritten.
	if same := rawTargetFunctionalTernary(ctxRetain, fnType, ternary); same != ternary {
		t.Fatalf("parameterized target should not be rewritten, got %q", same.String(ctxRetain))
	}

	// Strict Precision must remain untouched.
	ctxStrict := &class_context.ClassContext{ClassName: "demo.Caller", RetainUnprovedSource: false}
	if same := rawTargetFunctionalTernary(ctxStrict, rawTarget, ternary); same != ternary {
		t.Fatalf("strict Precision mode should not rewrite ternary, got %q", same.String(ctxStrict))
	}
}
