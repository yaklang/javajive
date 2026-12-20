package core

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestApplyPolyMethodRefReturnTargetRetainedJDKAndCastReceiver(t *testing.T) {
	makeMethodRef := func(capture values.JavaValue, instDesc string) *values.CustomValue {
		return &values.CustomValue{
			Flag:                "lambda",
			IsMethodRef:         true,
			InstantiatedMtdDesc: instDesc,
			CapturesKnown:       true,
			Captures:            []values.JavaValue{capture},
		}
	}

	rawRef := values.NewJavaRef(&utils.VariableId{Name: "var1"}, nil, types.NewJavaClass("example.Fn0"))
	castRecv := &values.CastExpression{
		Binding:    true,
		Value:      values.NewJavaRef(&utils.VariableId{Name: "var2"}, nil, types.NewJavaClass("example.Fn1")),
		TargetType: types.NewJavaClass("example.Fn1"),
	}
	paramCastRecv := &values.CastExpression{
		Binding:    true,
		Value:      rawRef,
		TargetType: types.NewParameterizedType("example.Fn1", []types.JavaType{types.NewJavaTypeVariable("T1"), types.NewJavaTypeVariable("R")}),
	}

	supplierR := types.NewParameterizedType("java.util.function.Supplier", []types.JavaType{types.NewJavaTypeVariable("R")})
	functionT1R := types.NewParameterizedType("java.util.function.Function", []types.JavaType{types.NewJavaTypeVariable("T1"), types.NewJavaTypeVariable("R")})
	supplierStr := types.NewParameterizedType("java.util.function.Supplier", []types.JavaType{types.NewJavaClass("java.lang.String")})

	retainedCtx := &class_context.ClassContext{
		RetainUnprovedSource: true,
		ClassSig:             "<T1:Ljava/lang/Object;R:Ljava/lang/Object;>Ljava/lang/Object;",
		TypeParams:           []string{"T1", "R"},
	}
	strictCtx := &class_context.ClassContext{
		RetainUnprovedSource: false,
		ClassSig:             retainedCtx.ClassSig,
		TypeParams:           retainedCtx.TypeParams,
	}

	// 1. Raw JavaRef receiver targeting Supplier<R>: recovers R only in retained mode.
	mr1 := makeMethodRef(rawRef, "()Ljava/lang/Object;")
	applyPolyMethodRefReturnTargetRetained(strictCtx, mr1, supplierR)
	if mr1.LambdaReturnTarget != nil {
		t.Fatalf("strict mode must leave LambdaReturnTarget nil, got %v", mr1.LambdaReturnTarget)
	}
	applyPolyMethodRefReturnTargetRetained(retainedCtx, mr1, supplierR)
	if mr1.LambdaReturnTarget == nil || mr1.LambdaReturnTarget.String(retainedCtx) != "R" {
		t.Fatalf("retained raw receiver Supplier<R> target = %v, want R", mr1.LambdaReturnTarget)
	}

	// 2. Binding raw CastExpression receiver targeting Function<T1, R>: recovers R.
	mr2 := makeMethodRef(castRecv, "(Ljava/lang/Object;)Ljava/lang/Object;")
	applyPolyMethodRefReturnTargetRetained(retainedCtx, mr2, functionT1R)
	if mr2.LambdaReturnTarget == nil || mr2.LambdaReturnTarget.String(retainedCtx) != "R" {
		t.Fatalf("retained raw-cast receiver Function<T1,R> target = %v, want R", mr2.LambdaReturnTarget)
	}

	// 3. Parameterized CastExpression receiver stays untouched.
	mr3 := makeMethodRef(paramCastRecv, "(Ljava/lang/Object;)Ljava/lang/Object;")
	applyPolyMethodRefReturnTargetRetained(retainedCtx, mr3, functionT1R)
	if mr3.LambdaReturnTarget != nil {
		t.Fatalf("parameterized cast receiver should not set LambdaReturnTarget, got %v", mr3.LambdaReturnTarget)
	}

	// 4. Concrete non-type-variable return stays untouched.
	mr4 := makeMethodRef(rawRef, "()Ljava/lang/Object;")
	applyPolyMethodRefReturnTargetRetained(retainedCtx, mr4, supplierStr)
	if mr4.LambdaReturnTarget != nil {
		t.Fatalf("concrete return type should not set LambdaReturnTarget, got %v", mr4.LambdaReturnTarget)
	}
}
