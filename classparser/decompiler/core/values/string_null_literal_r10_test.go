package values

import (
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestStringLiteralNullIsNotNullReference(t *testing.T) {
	strPrimNull := NewJavaLiteral("null", types.NewJavaPrimer(types.JavaString))
	strClsNull := NewJavaLiteral("null", types.NewJavaClass("java.lang.String"))
	objNull := NewJavaLiteral("null", types.NewJavaClass("java.lang.Object"))
	origNull := NewOriginalNullLiteral(12)

	if IsNullLiteral(strPrimNull) {
		t.Fatal("JavaString literal \"null\" must not be classified as null reference")
	}
	if IsNullLiteral(strClsNull) {
		t.Fatal("java.lang.String literal \"null\" must not be classified as null reference")
	}
	if !IsNullLiteral(objNull) {
		t.Fatal("Object-typed null literal must be classified as null reference")
	}
	if !IsNullLiteral(origNull) {
		t.Fatal("NewOriginalNullLiteral must be classified as null reference")
	}
	if !IsNullLiteral(JavaNull) {
		t.Fatal("JavaNull sentinel must be classified as null reference")
	}

	strRef := NewJavaRef(utils.NewRootVariableId(), strPrimNull, types.NewJavaClass("java.lang.String"))
	if strRef.IsNullInitialized() {
		t.Fatal("local initialized with String literal \"null\" must not report IsNullInitialized")
	}
	nullRef := NewJavaRef(utils.NewRootVariableId(), origNull, types.NewJavaClass("java.lang.Object"))
	if !nullRef.IsNullInitialized() {
		t.Fatal("local initialized with ACONST_NULL must report IsNullInitialized")
	}

	ctx := &class_context.ClassContext{RetainUnprovedSource: true}
	arg := NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.lang.String"))
	arg.Id.SetName("input")
	eqDesc := "(Ljava/lang/Object;)Z"
	eqType := types.NewJavaFuncType(eqDesc, []types.JavaType{types.NewJavaClass("java.lang.Object")}, types.NewJavaPrimer(types.JavaBoolean))

	strCall := &FunctionCallExpression{
		Object:       strPrimNull,
		ClassName:    "java.lang.String",
		FunctionName: "equals",
		Descriptor:   eqDesc,
		Kind:         InvokeVirtual,
		FuncType:     eqType,
		Arguments:    []JavaValue{arg},
	}
	gotStr := strCall.String(ctx)
	if !strings.HasPrefix(gotStr, `"null".equals(`) {
		t.Fatalf("String literal receiver \"null\".equals rendered as %q, want prefix `\"null\".equals(`", gotStr)
	}

	nullCall := &FunctionCallExpression{
		Object:       origNull,
		ClassName:    "java.lang.String",
		FunctionName: "equals",
		Descriptor:   eqDesc,
		Kind:         InvokeVirtual,
		FuncType:     eqType,
		Arguments:    []JavaValue{arg},
	}
	gotNull := nullCall.String(ctx)
	if !strings.HasPrefix(gotNull, `((String)(null)).equals(`) {
		t.Fatalf("null receiver rendered as %q, want prefix `((String)(null)).equals(`", gotNull)
	}
}
