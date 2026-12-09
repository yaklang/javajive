package statements

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestReturnStatementBooleanToIntegralConversion(t *testing.T) {
	boolExpr := values.NewCustomValue(
		func(*class_context.ClassContext) string { return "this.check(var1)" },
		func() types.JavaType { return types.NewJavaPrimer(types.JavaBoolean) },
	)

	tests := []struct {
		ret  string
		want string
	}{
		{types.JavaInteger, "return ((this.check(var1)) ? 1 : 0)"},
		{types.JavaByte, "return (byte) ((this.check(var1)) ? 1 : 0)"},
		{types.JavaShort, "return (short) ((this.check(var1)) ? 1 : 0)"},
		{types.JavaChar, "return (char) ((this.check(var1)) ? 1 : 0)"},
	}
	for _, tc := range tests {
		ctx := &class_context.ClassContext{
			FunctionType: &types.JavaFuncType{ReturnType: types.NewJavaPrimer(tc.ret)},
		}
		if got := NewReturnStatement(boolExpr).String(ctx); got != tc.want {
			t.Fatalf("return %s got %q, want %q", tc.ret, got, tc.want)
		}
	}

	// Non-canonical int literal typed as boolean must NOT be wrapped in a boolean ternary.
	intCtx := &class_context.ClassContext{
		FunctionType: &types.JavaFuncType{ReturnType: types.NewJavaPrimer(types.JavaInteger)},
	}
	nonCanonical := values.NewJavaLiteral(2, types.NewJavaPrimer(types.JavaBoolean))
	if got := NewReturnStatement(nonCanonical).String(intCtx); got != "return 2" {
		t.Fatalf("non-canonical literal return got %q, want \"return 2\"", got)
	}

	// Boolean local returned from int method also converts cleanly.
	boolRef := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaPrimer(types.JavaBoolean))
	boolRef.Id.SetName("flag")
	if got := NewReturnStatement(boolRef).String(intCtx); got != "return ((flag) ? 1 : 0)" {
		t.Fatalf("boolean ref return got %q, want \"return ((flag) ? 1 : 0)\"", got)
	}
}
